package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/ai"
	"github.com/p1ngu/rmm/internal/auth"
	"github.com/p1ngu/rmm/internal/config"
	"github.com/p1ngu/rmm/internal/hub"
	"github.com/p1ngu/rmm/internal/jobs"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/remote"
	"github.com/p1ngu/rmm/internal/store"
)

// CI-only PostgreSQL, through the real router (RFC #349): what a caller can
// name as a script's execution mode, what omitting it means, and what happens
// to a sandboxed job whose device runs an agent that predates the mode. Such a
// job is neither refused nor failed and never sent; it carries
// requires_agent_version until the device is updated, and is sent then.
func TestExecutionModeThroughTheAPIE2E(t *testing.T) {
	url := os.Getenv("RMM_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RMM_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	st := newTestStore(t, url)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	suffix := uuid.NewString()[:8]
	oldAgent, err := st.CreateAgent(ctx, "old-"+suffix, "linux", "amd64", "0.14.2", "tok-old-"+suffix, nil, nil)
	must(err)
	newAgent, err := st.CreateAgent(ctx, "new-"+suffix, "linux", "amd64", models.MinAgentVersionExecutionMode, "tok-new-"+suffix, nil, nil)
	must(err)

	live := hub.New()
	oldFrames := live.Add(oldAgent.ID, func() {})
	newFrames := live.Add(newAgent.ID, func() {})
	cfg := &config.Config{APIRateLimit: 100000}
	svc := jobs.New(st, live).WithSettings(cfg)
	chat := ai.NewEngine(ai.NewClient("", "", ""), st, nil, nil, cfg)
	handler := New(cfg, st, live, svc, remote.NewManager(st, live, "", "", "", false, false), remote.NewRelay(), chat, nil, nil).Router()

	admin, err := st.CreateUser(ctx, "mode-admin-"+uuid.NewString(), "hash", models.RoleAdmin)
	must(err)
	token := auth.NewToken()
	must(st.CreateSession(ctx, admin.ID, auth.Hash(token), time.Now().Add(time.Hour)))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "198.51.100.7:1234"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	decodeJob := func(rec *httptest.ResponseRecorder, want int) models.Job {
		t.Helper()
		if rec.Code != want {
			t.Fatalf("status %d (want %d): %s", rec.Code, want, rec.Body.String())
		}
		var j models.Job
		must(json.Unmarshal(rec.Body.Bytes(), &j))
		return j
	}
	propose := func(agentID, extra string) *httptest.ResponseRecorder {
		return call(http.MethodPost, "/api/jobs", `{"agent_id":"`+agentID+`","shell":"bash","script":"uptime","description":"d"`+extra+`}`)
	}
	frameWaiting := func(ch <-chan []byte) bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	}

	// What can be named, and what omitting it means.
	if j := decodeJob(propose(newAgent.ID, ``), http.StatusCreated); j.ExecutionMode != models.ExecSandboxed {
		t.Errorf("a job with no execution_mode is %q, want sandboxed", j.ExecutionMode)
	}
	if j := decodeJob(propose(newAgent.ID, `,"execution_mode":"elevated"`), http.StatusCreated); j.ExecutionMode != models.ExecElevated {
		t.Errorf("an elevated job is %q", j.ExecutionMode)
	}
	for name, extra := range map[string]string{
		"an unknown mode": `,"execution_mode":"root"`,
		"null":            `,"execution_mode":null`,
		"an empty string": `,"execution_mode":""`,
		"a number":        `,"execution_mode":1`,
		"a repeated key":  `,"execution_mode":"elevated","execution_mode":"sandboxed"`,
		"another casing":  `,"execution_mode":"Elevated"`,
		"a list":          `,"execution_mode":["elevated"]`,
		"padding":         `,"execution_mode":" elevated"`,
	} {
		if rec := propose(newAgent.ID, extra); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400: %s", name, rec.Code, rec.Body.String())
		}
	}

	// A device on an agent that predates the mode: held, not refused, not failed,
	// and never sent.
	held := decodeJob(propose(oldAgent.ID, ``), http.StatusCreated)
	if held.Status != models.JobAwaitingApproval || held.RequiresAgentVersion != models.MinAgentVersionExecutionMode {
		t.Fatalf("sandboxed job on 0.14.2 = (%q, requires %q), want awaiting_approval requiring %s", held.Status, held.RequiresAgentVersion, models.MinAgentVersionExecutionMode)
	}
	elevated := decodeJob(propose(oldAgent.ID, `,"execution_mode":"elevated"`), http.StatusCreated)
	if elevated.RequiresAgentVersion != "" {
		t.Errorf("an elevated job on 0.14.2 is held: requires %q", elevated.RequiresAgentVersion)
	}

	approved := decodeJob(call(http.MethodPost, "/api/jobs/"+held.ID+"/approve", ``), http.StatusOK)
	if approved.Status != models.JobPending || approved.RequiresAgentVersion == "" {
		t.Fatalf("approved sandboxed job on 0.14.2 = (%q, requires %q), want pending and still held", approved.Status, approved.RequiresAgentVersion)
	}
	if frameWaiting(oldFrames) {
		t.Fatal("a sandboxed job was sent to an agent that would run it with full rights")
	}
	listed := decodeJob(call(http.MethodGet, "/api/jobs/"+held.ID, ``), http.StatusOK)
	if listed.Status != models.JobPending || listed.RequiresAgentVersion == "" {
		t.Errorf("reading the held job back = (%q, requires %q)", listed.Status, listed.RequiresAgentVersion)
	}

	// Control: an elevated job runs on the same old agent, as it always has.
	sent := decodeJob(call(http.MethodPost, "/api/jobs/"+elevated.ID+"/approve", ``), http.StatusOK)
	if sent.Status != models.JobSent || !frameWaiting(oldFrames) {
		t.Fatalf("elevated job on 0.14.2 = %q, want sent with a frame", sent.Status)
	}
	// Control: a sandboxed job is sent on approval to an agent that enforces the mode.
	onNew := decodeJob(propose(newAgent.ID, ``), http.StatusCreated)
	if got := decodeJob(call(http.MethodPost, "/api/jobs/"+onNew.ID+"/approve", ``), http.StatusOK); got.Status != models.JobSent || !frameWaiting(newFrames) {
		t.Fatalf("sandboxed job on 0.15.0 = %q, want sent with a frame", got.Status)
	}

	// The device updates: the flag goes and the held job is sent.
	must(st.RefreshAgentInfo(ctx, oldAgent.ID, store.HostnameOnly("old-"+suffix), "linux", "amd64", models.MinAgentVersionExecutionMode))
	svc.DispatchPending(ctx, oldAgent.ID)
	after := decodeJob(call(http.MethodGet, "/api/jobs/"+held.ID, ``), http.StatusOK)
	if after.Status != models.JobSent || after.RequiresAgentVersion != "" || !frameWaiting(oldFrames) {
		t.Fatalf("after the update = (%q, requires %q), want sent and no longer held", after.Status, after.RequiresAgentVersion)
	}

	// The library: omitting the mode is sandboxed, naming one is kept, a bad one is refused.
	create := func(extra string) *httptest.ResponseRecorder {
		return call(http.MethodPost, "/api/scripts", `{"name":"mode-`+uuid.NewString()[:8]+`","shell":"bash","body":"uptime"`+extra+`}`)
	}
	var made models.Script
	rec := create(``)
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &made) != nil || made.ExecutionMode != models.ExecSandboxed {
		t.Fatalf("a script with no mode: %d %s", rec.Code, rec.Body.String())
	}
	rec = create(`,"execution_mode":"elevated"`)
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &made) != nil || made.ExecutionMode != models.ExecElevated {
		t.Fatalf("an elevated script: %d %s", rec.Code, rec.Body.String())
	}
	if rec := create(`,"execution_mode":"root"`); rec.Code != http.StatusBadRequest {
		t.Errorf("a script with an unknown mode: %d, want 400", rec.Code)
	}
}
