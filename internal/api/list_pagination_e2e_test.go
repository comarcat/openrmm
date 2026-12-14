package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/auth"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/store"
)

// TestListPaginationAndSearchE2E exercises pagination, search, batch grouping,
// input bounds and multi-tenant scope isolation against a real PostgreSQL
// database and the full authenticated HTTP router for jobs, checks, policies,
// scripts, scheduled tasks and patch policies.
func TestListPaginationAndSearchE2E(t *testing.T) {
	f := newUsersFixture(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	doAs := func(token, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		saved := f.token
		f.token = token
		defer func() { f.token = saved }()
		return f.do(method, path, body)
	}
	mustJSON := func(tb testing.TB, token, method, path, body string, want int, out any) {
		tb.Helper()
		rec := doAs(token, method, path, body)
		if rec.Code != want {
			tb.Fatalf("%s %s = %d, want %d; body=%s", method, path, rec.Code, want, rec.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				tb.Fatalf("unmarshal %s %s: %v; body=%s", method, path, err, rec.Body.String())
			}
		}
	}

	// Two tenants (Client A and Client B), each with a site and devices.
	clientA, err := f.store.CreateClient(ctx, "TenantA-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	siteA, err := f.store.CreateSite(ctx, clientA.ID, "SiteA-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	clientB, err := f.store.CreateClient(ctx, "TenantB-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	siteB, err := f.store.CreateSite(ctx, clientB.ID, "SiteB-"+suffix)
	if err != nil {
		t.Fatal(err)
	}

	mkAgent := func(host string, siteID string) *models.Agent {
		t.Helper()
		a, err := f.store.CreateAgent(ctx, host, "linux", "amd64", "0.14.0", "hash-"+uuid.NewString(), &siteID, nil)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	agentA1 := mkAgent("alpha-web-01", siteA.ID)
	agentA2 := mkAgent("alpha-web-02", siteA.ID)
	agentA3 := mkAgent("alpha-db-01", siteA.ID)
	agentB1 := mkAgent("beta-secret-99", siteB.ID)

	// Restricted technician scoped strictly to Client A, with view access to all
	// list endpoints including patch policies.
	roleKey := "scoped-viewer-" + suffix
	if _, err := f.store.CreateRole(ctx, &models.Role{
		Key:  roleKey,
		Name: "Scoped viewer " + suffix,
		Permissions: []string{
			models.PermDevicesView, models.PermJobsView, models.PermChecksView,
			models.PermTasksView, models.PermPoliciesView, models.PermScriptsView,
			models.PermPatchesView, models.PermPatchPoliciesManage,
		},
	}); err != nil {
		t.Fatal(err)
	}
	scopedUser, err := f.store.CreateUserWithScopes(ctx, "techA-"+suffix, "hash", roleKey,
		[]models.UserScope{{ScopeType: models.ScopeClient, ScopeID: clientA.ID}})
	if err != nil {
		t.Fatal(err)
	}
	scopedToken := auth.NewToken()
	if err := f.store.CreateSession(ctx, scopedUser.ID, auth.Hash(scopedToken), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	// ---- 1. JOBS: pagination past 100, search, LIKE escaping, batch grouping, SQL scope ----
	t.Run("jobs", func(t *testing.T) {
		// Create 3 older jobs on Client A (including 1 awaiting_approval, 1 with
		// literal % and _ in its description, and 1 bulk batch across 3 Client A
		// devices), then 110 newer jobs on Client B so any post-LIMIT scope
		// filter would have dropped every Client A job.
		olderAwaiting, err := f.store.CreateJob(ctx, &models.Job{
			AgentID: agentA1.ID, Type: models.JobRunScript,
			Description: "Approve legacy spooler fix", Shell: "bash", Script: "echo ok",
			Status: models.JobAwaitingApproval, RequiresApproval: true, CreatedBy: f.admin.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		literalWild, err := f.store.CreateJob(ctx, &models.Job{
			AgentID: agentA2.ID, Type: models.JobRunScript,
			Description: "Verify 100%_disk_check", Shell: "python", Script: "print(1)",
			Status: models.JobCompleted, RequiresApproval: false, CreatedBy: scopedUser.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		batchID := uuid.NewString()
		for _, ag := range []*models.Agent{agentA1, agentA2, agentA3} {
			if _, err := f.store.CreateJob(ctx, &models.Job{
				AgentID: ag.ID, Type: models.JobRunScript,
				Description: "Bulk patch rollout", Shell: "bash", Script: "apt upgrade",
				Status: models.JobAwaitingApproval, RequiresApproval: true, CreatedBy: f.admin.ID,
				BatchID: &batchID,
			}); err != nil {
				t.Fatal(err)
			}
		}
		// 110 newer Client B jobs (well past the legacy LIMIT 100 cap).
		for i := 0; i < 110; i++ {
			desc := fmt.Sprintf("ClientB job %03d", i)
			if i == 0 {
				desc = "ClientBSecretPayrollRun"
			}
			if _, err := f.store.CreateJob(ctx, &models.Job{
				AgentID: agentB1.ID, Type: models.JobRunScript,
				Description: desc, Shell: "sh", Script: "true",
				Status: models.JobCompleted, RequiresApproval: false, CreatedBy: f.admin.ID,
			}); err != nil {
				t.Fatal(err)
			}
		}

		type jobsResp struct {
			Jobs       []models.Job `json:"jobs"`
			Total      int          `json:"total"`
			Limit      int          `json:"limit"`
			Offset     int          `json:"offset"`
			NextOffset *int         `json:"next_offset"`
			Counts     *struct {
				All      int `json:"all"`
				Awaiting int `json:"awaiting"`
			} `json:"counts"`
		}

		// Admin pages through all 115 jobs in chunks of 50 with zero overlap.
		seen := map[string]bool{}
		for _, off := range []int{0, 50, 100} {
			var page jobsResp
			mustJSON(t, f.token, http.MethodGet, fmt.Sprintf("/api/jobs?limit=50&offset=%d", off), "", http.StatusOK, &page)
			if page.Counts == nil || page.Total != 115 || page.Counts.All != 115 || page.Counts.Awaiting != 4 {
				t.Fatalf("admin offset=%d totals=(%d,%+v), want (115,{115,4})", off, page.Total, page.Counts)
			}
			if off < 100 && (page.NextOffset == nil || *page.NextOffset != off+50) {
				t.Fatalf("admin offset=%d next_offset=%v, want %d", off, page.NextOffset, off+50)
			}
			if off == 100 && page.NextOffset != nil {
				t.Fatalf("admin last page next_offset=%d, want nil", *page.NextOffset)
			}
			for _, j := range page.Jobs {
				if seen[j.ID] {
					t.Fatalf("duplicate job %s across pages", j.ID)
				}
				seen[j.ID] = true
			}
		}
		if len(seen) != 115 {
			t.Fatalf("paged through %d distinct jobs, want 115", len(seen))
		}

		// counts=0 skips the full-table all/awaiting badge query while returning exact status total.
		var badgeOnly jobsResp
		mustJSON(t, f.token, http.MethodGet, "/api/jobs?status=awaiting_approval&limit=1&counts=0", "", http.StatusOK, &badgeOnly)
		if badgeOnly.Counts != nil || badgeOnly.Total != 4 || len(badgeOnly.Jobs) != 1 {
			t.Fatalf("counts=0 reply = total=%d len=%d counts=%+v, want (4,1,nil)", badgeOnly.Total, len(badgeOnly.Jobs), badgeOnly.Counts)
		}

		// Status filter finds older awaiting_approval jobs behind >100 newer completed jobs.
		var awaiting jobsResp
		mustJSON(t, f.token, http.MethodGet, "/api/jobs?status=awaiting_approval&limit=50&offset=0", "", http.StatusOK, &awaiting)
		if awaiting.Total != 4 || len(awaiting.Jobs) != 4 {
			t.Fatalf("awaiting = total %d len %d, want 4", awaiting.Total, len(awaiting.Jobs))
		}
		foundOlder := false
		for _, j := range awaiting.Jobs {
			if j.ID == olderAwaiting.ID {
				foundOlder = true
			}
		}
		if !foundOlder {
			t.Fatalf("older awaiting_approval job %s missing behind 110 newer jobs", olderAwaiting.ID)
		}

		// Literal LIKE escaping: searching "100%_" must match only literalWild, not all 115 jobs.
		var esc jobsResp
		mustJSON(t, f.token, http.MethodGet, "/api/jobs?q="+url.QueryEscape("100%_"), "", http.StatusOK, &esc)
		if esc.Total != 1 || len(esc.Jobs) != 1 || esc.Jobs[0].ID != literalWild.ID {
			t.Fatalf("escaped search = total %d ids=%d, want only %s", esc.Total, len(esc.Jobs), literalWild.ID)
		}

		// Search by creator username finds jobs created by scopedUser.
		var byCreator jobsResp
		mustJSON(t, f.token, http.MethodGet, "/api/jobs?q="+url.QueryEscape(scopedUser.Username), "", http.StatusOK, &byCreator)
		if byCreator.Total != 1 || len(byCreator.Jobs) != 1 || byCreator.Jobs[0].ID != literalWild.ID {
			t.Fatalf("search by creator username = total %d, want 1", byCreator.Total)
		}

		// group_batches=1: 3-device batch counts as 1 logical item; searching for
		// a single hostname inside that batch MUST return all 3 devices of the
		// batch so BatchCard never displays "Approve 1" while approveBatch approves 3.
		var grouped jobsResp
		mustJSON(t, f.token, http.MethodGet, "/api/jobs?status=awaiting_approval&group_batches=1&q=alpha-db-01", "", http.StatusOK, &grouped)
		if grouped.Total != 1 {
			t.Fatalf("grouped search total = %d, want 1 batch card", grouped.Total)
		}
		if len(grouped.Jobs) != 3 {
			t.Fatalf("grouped batch search returned %d jobs, want all 3 batch members", len(grouped.Jobs))
		}

		// Multi-tenant scope isolation: scopedUser (Client A) sees ALL 5 Client A
		// jobs even though 110 newer Client B jobs exist, counts only Client A,
		// and searching Client B's secret keyword leaks nothing.
		var scopedAll jobsResp
		mustJSON(t, scopedToken, http.MethodGet, "/api/jobs?limit=50&offset=0", "", http.StatusOK, &scopedAll)
		if scopedAll.Counts == nil || scopedAll.Total != 5 || len(scopedAll.Jobs) != 5 || scopedAll.Counts.All != 5 || scopedAll.Counts.Awaiting != 4 {
			t.Fatalf("scoped Client A jobs = total=%d len=%d counts=%+v, want (5,5,{5,4})",
				scopedAll.Total, len(scopedAll.Jobs), scopedAll.Counts)
		}
		for _, j := range scopedAll.Jobs {
			if j.AgentID == agentB1.ID {
				t.Fatalf("cross-tenant leak: Client B job %s returned to Client A user", j.ID)
			}
		}
		var scopedLeak jobsResp
		mustJSON(t, scopedToken, http.MethodGet, "/api/jobs?q=ClientBSecretPayrollRun", "", http.StatusOK, &scopedLeak)
		if scopedLeak.Total != 0 || len(scopedLeak.Jobs) != 0 {
			t.Fatalf("cross-tenant search leak: total=%d len=%d", scopedLeak.Total, len(scopedLeak.Jobs))
		}

		// Row-budget amplification bound for group_batches=1: add 2 more 3-device
		// batches (3 batches total on Client A with status=awaiting_approval plus
		// olderAwaiting = 4 logical items, 10 awaiting rows). With MaxGroupedRows=6,
		// a page asking for limit=50 stops after 2 complete batches (6 rows) and
		// advances NextOffset=2; following NextOffset yields the remaining groups
		// with zero skipped or split batches. Even when MaxGroupedRows=2 is smaller
		// than batch 1 (3 rows), batch 1 is returned completely intact.
		for _, tag := range []string{"RowBudgetBatch-2", "RowBudgetBatch-3"} {
			bid := uuid.NewString()
			for _, ag := range []*models.Agent{agentA1, agentA2, agentA3} {
				if _, err := f.store.CreateJob(ctx, &models.Job{
					AgentID: ag.ID, Type: models.JobRunScript,
					Description: tag, Shell: "bash", Script: "echo ok",
					Status: models.JobAwaitingApproval, RequiresApproval: true, CreatedBy: f.admin.ID,
					BatchID: &bid,
				}); err != nil {
					t.Fatal(err)
				}
			}
		}
		p1, err := f.store.ListJobsPage(ctx, store.JobListOptions{
			ScopeUserID:    scopedUser.ID,
			Status:         models.JobAwaitingApproval,
			Limit:          50,
			Offset:         0,
			GroupBatches:   true,
			MaxGroupedRows: 6,
		})
		if err != nil {
			t.Fatalf("ListJobsPage row budget p1: %v", err)
		}
		if p1.Total != 4 || len(p1.Jobs) != 6 || p1.NextOffset == nil || *p1.NextOffset != 2 {
			t.Fatalf("row-budget p1 = total=%d rows=%d next=%v, want (4, 6, 2)", p1.Total, len(p1.Jobs), p1.NextOffset)
		}
		p2, err := f.store.ListJobsPage(ctx, store.JobListOptions{
			ScopeUserID:    scopedUser.ID,
			Status:         models.JobAwaitingApproval,
			Limit:          50,
			Offset:         *p1.NextOffset,
			GroupBatches:   true,
			MaxGroupedRows: 6,
		})
		if err != nil {
			t.Fatalf("ListJobsPage row budget p2: %v", err)
		}
		if len(p2.Jobs) != 4 || p2.NextOffset != nil {
			t.Fatalf("row-budget p2 = rows=%d next=%v, want (4, nil)", len(p2.Jobs), p2.NextOffset)
		}
		// Single oversized batch (3 rows > budget 2) is NEVER split.
		oversized, err := f.store.ListJobsPage(ctx, store.JobListOptions{
			ScopeUserID:    scopedUser.ID,
			Status:         models.JobAwaitingApproval,
			Limit:          50,
			Offset:         0,
			GroupBatches:   true,
			MaxGroupedRows: 2,
		})
		if err != nil {
			t.Fatalf("ListJobsPage oversized batch: %v", err)
		}
		if len(oversized.Jobs) != 3 || oversized.NextOffset == nil || *oversized.NextOffset != 1 {
			t.Fatalf("oversized batch = rows=%d next=%v, want (3 intact rows, next=1)", len(oversized.Jobs), oversized.NextOffset)
		}

		// Invalid query parameters (including NUL bytes and invalid UTF-8) fail closed with 400.
		for _, bad := range []string{
			"/api/jobs?limit=0",
			"/api/jobs?limit=501",
			"/api/jobs?limit=abc",
			"/api/jobs?offset=-1",
			"/api/jobs?offset=1000001",
			"/api/jobs?status=bogus",
			"/api/jobs?group_batches=maybe",
			"/api/jobs?counts=maybe",
			"/api/jobs?q=foo%00bar",
			"/api/jobs?q=%ff",
			"/api/jobs?q=" + strings.Repeat("x", 201),
		} {
			if rec := doAs(f.token, http.MethodGet, bad, ""); rec.Code != http.StatusBadRequest {
				t.Errorf("GET %s = %d, want 400; body=%s", bad, rec.Code, rec.Body.String())
			}
		}
	})

	// Shared setup for policies, checks and tasks (Client A vs Client B).
	createPolicy := func(name, desc, clientID string) models.Policy {
		t.Helper()
		var p models.Policy
		body, _ := json.Marshal(map[string]any{"name": name, "description": desc})
		mustJSON(t, f.token, http.MethodPost, "/api/policies", string(body), http.StatusCreated, &p)
		if clientID != "" {
			asg, _ := json.Marshal(map[string]any{"scope_type": "client", "scope_id": clientID})
			mustJSON(t, f.token, http.MethodPost, "/api/policies/"+p.ID+"/assignments", string(asg), http.StatusCreated, nil)
		}
		return p
	}
	polA1 := createPolicy("Alpha Baseline", "Production servers for Client A", clientA.ID)
	polA2 := createPolicy("Alpha Workstations", "Laptops for Client A", clientA.ID)
	polB := createPolicy("SecretTenantBPolicy", "Confidential Client B policy", clientB.ID)
	_ = createPolicy("Unassigned Template", "Global draft", "")

	// ---- 2. POLICIES: paging, search, scope isolation ----
	t.Run("policies", func(t *testing.T) {
		type polResp struct {
			Policies []models.Policy `json:"policies"`
			Total    int             `json:"total"`
			Limit    int             `json:"limit"`
			Offset   int             `json:"offset"`
		}
		var page1, page2 polResp
		mustJSON(t, f.token, http.MethodGet, "/api/policies?limit=2&offset=0", "", http.StatusOK, &page1)
		mustJSON(t, f.token, http.MethodGet, "/api/policies?limit=2&offset=2", "", http.StatusOK, &page2)
		if page1.Total != 4 || len(page1.Policies) != 2 || len(page2.Policies) != 2 {
			t.Fatalf("policy pages = (%d/%d, %d/%d), want 4 total in 2+2", len(page1.Policies), page1.Total, len(page2.Policies), page2.Total)
		}
		var byDesc polResp
		mustJSON(t, f.token, http.MethodGet, "/api/policies?q=laptops", "", http.StatusOK, &byDesc)
		if byDesc.Total != 1 || len(byDesc.Policies) != 1 || byDesc.Policies[0].ID != polA2.ID {
			t.Fatalf("policy search = %+v, want only polA2", byDesc)
		}
		// Restricted user cannot find Client B policy by name or description.
		var scoped polResp
		mustJSON(t, scopedToken, http.MethodGet, "/api/policies?q=SecretTenantBPolicy", "", http.StatusOK, &scoped)
		if scoped.Total != 0 || len(scoped.Policies) != 0 {
			t.Fatalf("scoped policy search leaked Client B: %+v", scoped)
		}
		if rec := doAs(f.token, http.MethodGet, "/api/policies?limit=999", ""); rec.Code != http.StatusBadRequest {
			t.Errorf("limit=999 status = %d, want 400", rec.Code)
		}
	})

	// ---- 3. CHECKS: paging, search, redacted-attachment non-disclosure ----
	t.Run("checks", func(t *testing.T) {
		createCheck := func(name, kind string, atts []map[string]string) models.Check {
			t.Helper()
			payload := map[string]any{
				"name": name, "type": kind, "config": map[string]any{"host": "127.0.0.1"},
				"interval_sec": 300, "attachments": atts,
			}
			if kind == "memory" {
				payload["config"] = map[string]any{}
				payload["warn_threshold"] = 20
				payload["err_threshold"] = 10
			}
			body, _ := json.Marshal(payload)
			var c models.Check
			mustJSON(t, f.token, http.MethodPost, "/api/checks", string(body), http.StatusCreated, &c)
			return c
		}
		c1 := createCheck("Disk Root Check", "ping", []map[string]string{{"policy_id": polA1.ID}})
		c2 := createCheck("Shared Ping Check", "ping", []map[string]string{{"policy_id": polA1.ID}, {"policy_id": polB.ID}})
		_ = createCheck("ClientB Only Check", "memory", []map[string]string{{"policy_id": polB.ID}})

		type checkResp struct {
			Checks []models.Check `json:"checks"`
			Total  int            `json:"total"`
			Limit  int            `json:"limit"`
			Offset int            `json:"offset"`
		}
		var page1, page2 checkResp
		mustJSON(t, f.token, http.MethodGet, "/api/checks?limit=2&offset=0", "", http.StatusOK, &page1)
		mustJSON(t, f.token, http.MethodGet, "/api/checks?limit=2&offset=2", "", http.StatusOK, &page2)
		if page1.Total != 3 || len(page1.Checks) != 2 || len(page2.Checks) != 1 {
			t.Fatalf("check pages = (%d/%d, %d/%d), want 3 total in 2+1", len(page1.Checks), page1.Total, len(page2.Checks), page2.Total)
		}
		var searchHit checkResp
		mustJSON(t, f.token, http.MethodGet, "/api/checks?q="+url.QueryEscape("Disk Root"), "", http.StatusOK, &searchHit)
		if searchHit.Total != 1 || len(searchHit.Checks) != 1 || searchHit.Checks[0].ID != c1.ID {
			t.Fatalf("check search = %+v, want only c1", searchHit)
		}
		// Security: c2 is shared between polA1 (visible) and polB (redacted for
		// scopedUser). Searching for polB's name as scopedUser MUST NOT match c2!
		var redactedSearch checkResp
		mustJSON(t, scopedToken, http.MethodGet, "/api/checks?q=SecretTenantBPolicy", "", http.StatusOK, &redactedSearch)
		if redactedSearch.Total != 0 || len(redactedSearch.Checks) != 0 {
			t.Fatalf("redacted attachment leaked through check search: %+v", redactedSearch)
		}
		// Legitimate control: scopedUser CAN find c2 by its visible polA1 name.
		var visibleSearch checkResp
		mustJSON(t, scopedToken, http.MethodGet, "/api/checks?q="+url.QueryEscape("Shared Ping"), "", http.StatusOK, &visibleSearch)
		if visibleSearch.Total != 1 || len(visibleSearch.Checks) != 1 || visibleSearch.Checks[0].ID != c2.ID {
			t.Fatalf("scoped visible check search = %+v, want c2", visibleSearch)
		}
		if rec := doAs(f.token, http.MethodGet, "/api/checks?offset=-5", ""); rec.Code != http.StatusBadRequest {
			t.Errorf("offset=-5 status = %d, want 400", rec.Code)
		}
	})

	// ---- 4. SCRIPTS: paging, search, category filter ----
	t.Run("scripts", func(t *testing.T) {
		createScript := func(name, desc, cat, shell string) models.Script {
			t.Helper()
			body, _ := json.Marshal(map[string]any{
				"name": name, "description": desc, "category": cat, "shell": shell, "body": "echo ok",
			})
			var sc models.Script
			mustJSON(t, f.token, http.MethodPost, "/api/scripts", string(body), http.StatusCreated, &sc)
			return sc
		}
		_ = createScript("Clean Temp", "Removes old files", "Maintenance", "bash")
		s2 := createScript("Reset Spooler", "Restarts print queue", "Maintenance", "powershell")
		_ = createScript("Audit Ports", "Lists open sockets", "Security", "python")

		type scriptResp struct {
			Scripts []models.Script `json:"scripts"`
			Total   int             `json:"total"`
			Limit   int             `json:"limit"`
			Offset  int             `json:"offset"`
		}
		var page1, page2 scriptResp
		mustJSON(t, f.token, http.MethodGet, "/api/scripts?limit=2&offset=0", "", http.StatusOK, &page1)
		mustJSON(t, f.token, http.MethodGet, "/api/scripts?limit=2&offset=2", "", http.StatusOK, &page2)
		if page1.Total != 3 || len(page1.Scripts) != 2 || len(page2.Scripts) != 1 {
			t.Fatalf("script pages = (%d/%d, %d/%d), want 3 total in 2+1", len(page1.Scripts), page1.Total, len(page2.Scripts), page2.Total)
		}
		var combined scriptResp
		mustJSON(t, f.token, http.MethodGet, "/api/scripts?category=Maintenance&q=powershell", "", http.StatusOK, &combined)
		if combined.Total != 1 || len(combined.Scripts) != 1 || combined.Scripts[0].ID != s2.ID {
			t.Fatalf("script category+q search = %+v, want s2", combined)
		}
		for _, bad := range []string{
			"/api/scripts?category=" + strings.Repeat("c", 201),
			"/api/scripts?category=bad%00cat",
			"/api/scripts?q=bad%00query",
		} {
			if rec := doAs(f.token, http.MethodGet, bad, ""); rec.Code != http.StatusBadRequest {
				t.Errorf("GET %s = %d, want 400", bad, rec.Code)
			}
		}
	})

	// ---- 5. SCHEDULED TASKS: paging, search, redacted-attachment non-disclosure ----
	t.Run("tasks", func(t *testing.T) {
		createTask := func(name, shell string, atts []map[string]string) models.Task {
			t.Helper()
			body, _ := json.Marshal(map[string]any{
				"name": name, "shell": shell, "script": "echo ok",
				"schedule_kind": "interval", "interval_sec": 3600, "attachments": atts,
			})
			var task models.Task
			mustJSON(t, f.token, http.MethodPost, "/api/tasks", string(body), http.StatusCreated, &task)
			return task
		}
		t1 := createTask("Nightly Backup", "bash", []map[string]string{{"policy_id": polA1.ID}})
		t2 := createTask("Shared Maintenance Task", "python", []map[string]string{{"policy_id": polA1.ID}, {"policy_id": polB.ID}})
		_ = createTask("ClientB Only Task", "sh", []map[string]string{{"policy_id": polB.ID}})

		type taskResp struct {
			Tasks  []models.Task `json:"tasks"`
			Total  int           `json:"total"`
			Limit  int           `json:"limit"`
			Offset int           `json:"offset"`
		}
		var page1, page2 taskResp
		mustJSON(t, f.token, http.MethodGet, "/api/tasks?limit=2&offset=0", "", http.StatusOK, &page1)
		mustJSON(t, f.token, http.MethodGet, "/api/tasks?limit=2&offset=2", "", http.StatusOK, &page2)
		if page1.Total != 3 || len(page1.Tasks) != 2 || len(page2.Tasks) != 1 {
			t.Fatalf("task pages = (%d/%d, %d/%d), want 3 total in 2+1", len(page1.Tasks), page1.Total, len(page2.Tasks), page2.Total)
		}
		var byName taskResp
		mustJSON(t, f.token, http.MethodGet, "/api/tasks?q=Nightly", "", http.StatusOK, &byName)
		if byName.Total != 1 || len(byName.Tasks) != 1 || byName.Tasks[0].ID != t1.ID {
			t.Fatalf("task search = %+v, want t1", byName)
		}
		// Security: redacted attachment on shared task t2 must not match scopedUser's search.
		var leaked taskResp
		mustJSON(t, scopedToken, http.MethodGet, "/api/tasks?q=SecretTenantBPolicy", "", http.StatusOK, &leaked)
		if leaked.Total != 0 || len(leaked.Tasks) != 0 {
			t.Fatalf("redacted attachment leaked through task search: %+v", leaked)
		}
		// Control: visible search works for scopedUser.
		var visible taskResp
		mustJSON(t, scopedToken, http.MethodGet, "/api/tasks?q=python", "", http.StatusOK, &visible)
		if visible.Total != 1 || len(visible.Tasks) != 1 || visible.Tasks[0].ID != t2.ID {
			t.Fatalf("scoped visible task search = %+v, want t2", visible)
		}
		if rec := doAs(f.token, http.MethodGet, "/api/tasks?limit=0", ""); rec.Code != http.StatusBadRequest {
			t.Errorf("limit=0 status = %d, want 400", rec.Code)
		}
	})

	// ---- 6. PATCH POLICIES: paging, search, scope isolation ----
	t.Run("patch_policies", func(t *testing.T) {
		createPatchPol := func(name, reboot string, excl []string, clientID string) models.PatchPolicy {
			t.Helper()
			body, _ := json.Marshal(map[string]any{
				"name": name, "enabled": true, "auto_approve": []string{"security"},
				"auto_approve_age_days": 3, "exclusions": excl, "window_days": []int{0},
				"window_start_min": 60, "window_end_min": 180, "timezone": "UTC", "reboot": reboot,
			})
			var p models.PatchPolicy
			mustJSON(t, f.token, http.MethodPost, "/api/patch-policies", string(body), http.StatusCreated, &p)
			if clientID != "" {
				asg, _ := json.Marshal(map[string]any{"scope_type": "client", "scope_id": clientID})
				mustJSON(t, f.token, http.MethodPost, "/api/patch-policies/"+p.ID+"/assignments", string(asg), http.StatusCreated, nil)
			}
			return p
		}
		ppA := createPatchPol("Alpha Sunday Window", "if_required", []string{"KB5001234"}, clientA.ID)
		_ = createPatchPol("Alpha Never Reboot", "never", nil, clientA.ID)
		_ = createPatchPol("SecretTenantBPatchPolicy", "always", nil, clientB.ID)

		type ppResp struct {
			Policies []models.PatchPolicy `json:"policies"`
			Total    int                  `json:"total"`
			Limit    int                  `json:"limit"`
			Offset   int                  `json:"offset"`
		}
		var page1, page2 ppResp
		mustJSON(t, f.token, http.MethodGet, "/api/patch-policies?limit=2&offset=0", "", http.StatusOK, &page1)
		mustJSON(t, f.token, http.MethodGet, "/api/patch-policies?limit=2&offset=2", "", http.StatusOK, &page2)
		if page1.Total != 3 || len(page1.Policies) != 2 || len(page2.Policies) != 1 {
			t.Fatalf("patch policy pages = (%d/%d, %d/%d), want 3 total in 2+1", len(page1.Policies), page1.Total, len(page2.Policies), page2.Total)
		}
		var byExcl ppResp
		mustJSON(t, f.token, http.MethodGet, "/api/patch-policies?q=KB5001234", "", http.StatusOK, &byExcl)
		if byExcl.Total != 1 || len(byExcl.Policies) != 1 || byExcl.Policies[0].ID != ppA.ID {
			t.Fatalf("patch policy search = %+v, want ppA", byExcl)
		}
		var scopedLeak ppResp
		mustJSON(t, scopedToken, http.MethodGet, "/api/patch-policies?q=SecretTenantBPatchPolicy", "", http.StatusOK, &scopedLeak)
		if scopedLeak.Total != 0 || len(scopedLeak.Policies) != 0 {
			t.Fatalf("scoped patch policy search leaked Client B: %+v", scopedLeak)
		}
		if rec := doAs(f.token, http.MethodGet, "/api/patch-policies?limit=501", ""); rec.Code != http.StatusBadRequest {
			t.Errorf("limit=501 status = %d, want 400", rec.Code)
		}
	})

	// Unauthenticated request fails closed on all endpoints.
	for _, ep := range []string{"/api/jobs", "/api/checks", "/api/policies", "/api/scripts", "/api/tasks", "/api/patch-policies"} {
		if rec := doAs("", http.MethodGet, ep+"?limit=10", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("unauthenticated GET %s = %d, want 401", ep, rec.Code)
		}
	}
}
