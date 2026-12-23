package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
	"github.com/p1ngu/rmm/internal/store"
)

type historyPage struct {
	Items      []store.DeviceHistoryItem `json:"items"`
	HasMore    bool                      `json:"has_more"`
	NextCursor string                    `json:"next_cursor"`
	Categories []string                  `json:"categories"`
}

func (f *scriptFixture) history(t *testing.T, agentID, query string) historyPage {
	t.Helper()
	rec := f.do("GET", "/api/devices/"+agentID+"/history"+query, "")
	if rec.Code != 200 {
		t.Fatalf("history%s = %d %s", query, rec.Code, rec.Body.String())
	}
	var p historyPage
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func historyKinds(p historyPage) map[string]int {
	out := map[string]int{}
	for _, it := range p.Items {
		out[it.Kind]++
	}
	return out
}

// Runs in the PostgreSQL CI job. A device's History tab shows what it has
// done, from each record that keeps it: OS patch results (which agent_patches
// overwrites), restarts, agent updates and connection changes recorded by the
// agents trigger, jobs, alerts and the audit entries about the device.
func TestDeviceHistoryE2EIntegration(t *testing.T) {
	f := newScriptFixture(t)
	ctx := context.Background()
	c, err := f.store.CreateClient(ctx, "History-"+uuid.NewString()[:8])
	if err != nil {
		t.Fatal(err)
	}
	site, err := f.store.CreateSite(ctx, c.ID, "HQ")
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.store.CreateAgent(ctx, "HIST-"+uuid.NewString()[:8], "windows", "amd64", "0.13.2", "tok-"+uuid.NewString(), &site.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.store.CreateAgent(ctx, "OTHER-"+uuid.NewString()[:8], "windows", "amd64", "0.13.2", "tok-"+uuid.NewString(), &site.ID, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Connection, agent version and restart: from the agents row. A new
	// agent row starts online.
	if err := f.store.MarkAgentOffline(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetAgentStatus(ctx, a.ID, models.AgentOnline); err != nil {
		t.Fatal(err)
	}
	if err := f.store.TouchAgent(ctx, a.ID); err != nil { // already online: no new event
		t.Fatal(err)
	}
	if err := f.store.RefreshAgentInfo(ctx, a.ID, store.AgentNames{Shown: a.Hostname, Reported: a.Hostname}, "windows", "amd64", "0.14.0"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpsertInventory(ctx, a.ID, []byte(`{"hostname":"h","uptime_sec":7200}`)); err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpsertInventory(ctx, a.ID, []byte(`{"hostname":"h","uptime_sec":60}`)); err != nil {
		t.Fatal(err)
	}

	// OS patches: two results for installs the server asked for, one for a patch
	// the device does not have and one nobody asked to install, which are not
	// recorded.
	if err := f.store.UpsertPatchReport(ctx, a.ID, &protocol.PatchReportMsg{OS: "windows", Patches: []protocol.PatchItem{
		{Identifier: "KB5001", Title: "2026-12 Cumulative Update", Classification: "security", KB: "KB5001"},
		{Identifier: "KB5002", Title: "", Classification: "critical", KB: "KB5002"},
		{Identifier: "KB5003", Title: "Nobody approved this", Classification: "security", KB: "KB5003"},
	}}); err != nil {
		t.Fatal(err)
	}
	patches, err := f.store.ListAgentPatches(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range patches {
		if p.Identifier == "KB5003" {
			continue
		}
		if _, err := f.store.SetApproval(ctx, p.PatchID, "agent", a.ID, "approve", "manual", "tester"); err != nil {
			t.Fatal(err)
		}
	}
	claimed, err := f.store.ClaimApprovedPatches(ctx, a.ID, nil)
	if err != nil || len(claimed.Identifiers) != 2 {
		t.Fatalf("claimed %v, %v; want KB5001 and KB5002", claimed, err)
	}
	result := &protocol.PatchResultMsg{Results: []protocol.PatchResultItem{
		{Identifier: "KB5001", Success: true, RebootRequired: true, Error: "stale error"},
		{Identifier: "KB5002", Success: false, RebootRequired: true, Error: "0x80240022 download failed"},
		{Identifier: "KB5002", Success: false, Error: "the same one again"},
		{Identifier: "KB5003", Success: true},
		{Identifier: "KB-NOT-MINE", Success: false, Error: "forged"},
	}}
	for range 3 { // an agent that repeats itself adds nothing
		if err := f.store.ApplyPatchResult(ctx, a.ID, result); err != nil {
			t.Fatal(err)
		}
	}

	// A failed script, an alert, and an audit entry about the device.
	job, err := f.store.CreateJob(ctx, &models.Job{AgentID: a.ID, Type: models.JobRunScript, Description: "Clear temp", Shell: "powershell", Script: "x", Status: models.JobPending, CreatedBy: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetJobResult(ctx, job.ID, models.JobFailed, 1, "", "Access is denied."); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.RaiseAlert(ctx, &a.ID, "agent", nil, "warning", "Disk C: is 95% full"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.AddAudit(ctx, "alice", "device.move", a.ID, []byte(`{"site":"HQ"}`)); err != nil {
		t.Fatal(err)
	}
	if err := f.store.AddAudit(ctx, "alice", "script.update", a.ID, nil); err != nil { // not a device action
		t.Fatal(err)
	}
	// Another device's history stays its own.
	if err := f.store.SetAgentStatus(ctx, other.ID, models.AgentOnline); err != nil {
		t.Fatal(err)
	}

	p := f.history(t, a.ID, "")
	got := historyKinds(p)
	want := map[string]int{"patch_installed": 1, "patch_failed": 1, "restarted": 1, "agent_updated": 1, "job": 1, "alert_opened": 1, "device.move": 1}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("default history: %d × %s, want %d (all: %v)", got[k], k, n, got)
		}
	}
	for _, k := range []string{"online", "offline", "script.update"} {
		if got[k] != 0 {
			t.Errorf("default history includes %s: %v", k, got)
		}
	}
	for _, it := range p.Items {
		switch it.Kind {
		case "patch_failed":
			if it.Outcome != "failed" || it.Title != "KB5002" || it.Detail["error"] != "0x80240022 download failed" || it.Detail["reboot_required"] != false {
				t.Errorf("patch_failed entry = %+v", it)
			}
		case "patch_installed":
			if it.Outcome != "ok" || it.Title != "2026-12 Cumulative Update" || it.Detail["reboot_required"] != true || it.Detail["error"] != "" {
				t.Errorf("patch_installed entry = %+v", it)
			}
		case "agent_updated":
			if it.Detail["from"] != "0.13.2" || it.Detail["to"] != "0.14.0" {
				t.Errorf("agent_updated entry = %+v", it)
			}
		case "job":
			if it.Outcome != "failed" || it.Category != "scripts" || it.Detail["output_tail"] != "Access is denied." {
				t.Errorf("job entry = %+v", it)
			}
		}
	}

	conn := historyKinds(f.history(t, a.ID, "?categories=connection"))
	if conn["online"] != 1 || conn["offline"] != 1 || len(conn) != 2 {
		t.Errorf("connection history = %v, want one offline and one online", conn)
	}

	problems := historyKinds(f.history(t, a.ID, "?problems=1"))
	if len(problems) != 3 || problems["patch_failed"] != 1 || problems["job"] != 1 || problems["alert_opened"] != 1 {
		t.Errorf("problems only = %v, want the failed patch, the failed job and the alert", problems)
	}

	// Paging: two at a time, no entry twice, none lost.
	seen := map[string]bool{}
	query := "?limit=2"
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not end")
		}
		page := f.history(t, a.ID, query)
		for _, it := range page.Items {
			if seen[it.ID] {
				t.Fatalf("entry %s on two pages", it.ID)
			}
			seen[it.ID] = true
		}
		if !page.HasMore {
			break
		}
		query = "?limit=2&cursor=" + url.QueryEscape(page.NextCursor)
	}
	if len(seen) != len(p.Items) {
		t.Errorf("paging found %d entries, one page of 50 found %d", len(seen), len(p.Items))
	}
	// A page that ends with the last entry says there is nothing after it.
	if exact := f.history(t, a.ID, fmt.Sprintf("?limit=%d", len(p.Items))); exact.HasMore || exact.NextCursor != "" {
		t.Errorf("a page of exactly %d entries offers another one", len(p.Items))
	}

	// Someone who may see the device but not its patches, jobs or alerts
	// gets the rest of its history, and is told which categories they have.
	// What comes from the audit log needs the permission that log needs.
	if err := f.store.AddAudit(ctx, "alice", "remote.start", a.ID, nil); err != nil {
		t.Fatal(err)
	}
	as := func(perms ...string) (historyPage, map[string]int) {
		defer f.asUser(t, "", perms, nil)()
		page := f.history(t, a.ID, "?categories=updates,scripts,alerts,remote,device")
		return page, historyKinds(page)
	}
	limited, lk := as(models.PermDevicesView)
	if len(lk) != 2 || lk["restarted"] != 1 || lk["agent_updated"] != 1 {
		t.Errorf("devices.view only = %v, want the restart and the agent update", lk)
	}
	if !slices.Equal(limited.Categories, []string{"device", "connection"}) {
		t.Errorf("devices.view only may read %v, want device and connection", limited.Categories)
	}
	auditor, ak := as(models.PermDevicesView, models.PermAuditView)
	if ak["device.move"] != 1 || ak["remote.start"] != 1 || ak["restarted"] != 1 || ak["patch_failed"] != 0 {
		t.Errorf("devices.view and audit.view = %v", ak)
	}
	if !slices.Equal(auditor.Categories, []string{"remote", "device", "connection"}) {
		t.Errorf("devices.view and audit.view may read %v, want remote, device and connection", auditor.Categories)
	}

	for _, cursor := range []string{"yesterday", "2026-01-01T00:00:00Z%7C%00", "2026-01-01T00:00:00Z%7C%FF"} {
		if rec := f.do("GET", "/api/devices/"+a.ID+"/history?cursor="+cursor, ""); rec.Code != 400 {
			t.Errorf("a bad cursor = %d, want 400", rec.Code)
		}
	}
}

func TestHistoryRespectsSourceAccessIntegration(t *testing.T) {
	f := newScriptFixture(t)
	ctx := context.Background()
	site := func() *models.Site {
		t.Helper()
		c, err := f.store.CreateClient(ctx, "client-"+uuid.NewString())
		if err != nil {
			t.Fatal(err)
		}
		s, err := f.store.CreateSite(ctx, c.ID, "HQ")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	src, dst := site(), site()
	a, err := f.store.CreateAgent(ctx, "moved", "linux", "amd64", "1", "tok-"+uuid.NewString(), &src.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	observe := func(text string) {
		t.Helper()
		if _, _, err := f.store.RaiseAlert(ctx, &a.ID, "agent", nil, "warning", text); err != nil {
			t.Fatal(err)
		}
	}
	observe("former client")
	if err := f.store.SetAgentSite(ctx, a.ID, &dst.ID); err != nil {
		t.Fatal(err)
	}
	observe("new opening")
	observe("later observation")
	for _, action := range []string{"device.move", "remote.start", "patch.install"} {
		if err := f.store.AddAudit(ctx, "operator", action, a.ID, []byte(`{"site":"prior site"}`)); err != nil {
			t.Fatal(err)
		}
	}
	full := f.history(t, a.ID, "")
	if kinds := historyKinds(full); kinds["alert_opened"] != 2 || kinds["remote.start"] != 1 {
		t.Fatalf("unexpected unrestricted history: %v", kinds)
	}
	for _, it := range full.Items {
		if strings.HasPrefix(it.ID, "audit:") && it.Detail != nil {
			t.Errorf("unnecessary audit payload for %s", it.Kind)
		}
	}
	perms := []string{models.PermDevicesView, models.PermAlertsView, models.PermAuditView, models.PermPatchesView}
	restore := f.asUser(t, "", perms, []models.UserScope{{ScopeType: models.ScopeSite, ScopeID: src.ID}})
	if got := f.do("GET", "/api/devices/"+a.ID+"/history", "").Code; got != 403 {
		t.Errorf("former site returned %d", got)
	}
	restore()
	defer f.asUser(t, "", perms, []models.UserScope{{ScopeType: models.ScopeSite, ScopeID: dst.ID}})()
	for _, query := range []string{"", "?categories=alerts,device,remote,updates&limit=1", "?problems=1"} {
		page := f.history(t, a.ID, query)
		if slices.Contains(page.Categories, "remote") || page.HasMore || page.NextCursor != "" || len(page.Items) != 1 || page.Items[0].Title != "new opening" {
			t.Errorf("restricted history %q: kinds %v, categories %v, more %v, want only the original opening in the new site", query, historyKinds(page), page.Categories, page.HasMore)
		}
	}
}

func TestHistoryJobAuthorsIntegration(t *testing.T) {
	f := newScriptFixture(t)
	ctx := context.Background()
	user, err := f.store.CreateUser(ctx, "tech-"+uuid.NewString()[:8], "hash", models.RoleTech)
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.store.CreateAgent(ctx, "authors", "linux", "amd64", "1", "tok-"+uuid.NewString(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for _, prefix := range []string{"", "ai:", "mcp:"} {
		job, err := f.store.CreateJob(ctx, &models.Job{AgentID: a.ID, Type: models.JobRunScript, Description: "check", Shell: "bash", Script: "x", Status: models.JobPending, CreatedBy: prefix + user.ID})
		if err != nil {
			t.Fatal(err)
		}
		want["job:"+job.ID] = prefix + user.ID
		if err := f.store.SetJobResult(ctx, job.ID, models.JobFailed, 1, "", strings.Repeat("é", 600)); err != nil {
			t.Fatal(err)
		}
	}
	page := f.history(t, a.ID, "?categories=scripts")
	if len(page.Items) != len(want) {
		t.Fatalf("got %d jobs, want %d", len(page.Items), len(want))
	}
	for _, item := range page.Items {
		if item.Actor != want[item.ID] || item.ActorName != user.Username {
			t.Errorf("job %s lost its actor or display name", item.ID)
		}
		if item.Detail["output_tail"] != "…"+strings.Repeat("é", 300) {
			t.Error("wrong UTF-8 output tail")
		}
	}
}
