package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/p1ngu/rmm/internal/ai"
	"github.com/p1ngu/rmm/internal/auth"
	"github.com/p1ngu/rmm/internal/config"
	"github.com/p1ngu/rmm/internal/e2e"
	"github.com/p1ngu/rmm/internal/hub"
	"github.com/p1ngu/rmm/internal/jobs"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
	"github.com/p1ngu/rmm/internal/remote"
	"github.com/p1ngu/rmm/internal/scheduler"
	"github.com/p1ngu/rmm/internal/store"
)

// The whole of #350 against a real database, the real router, scheduler and
// job service, and a device on the agent WebSocket: a person links a task to
// a check through the API; the device reports the check failing; the task's
// job reaches that device with the check in its variables, once for the
// alert; its result is recorded; the alert's timeline links the job; the
// audit names the scheduler; and after a recovery the cooldown holds the
// next failure back.
func TestCheckFailureTaskEndToEnd(t *testing.T) {
	dbURL := os.Getenv("RMM_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("RMM_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	st := newTestStore(t, dbURL)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, err := st.CreateUser(ctx, "cft-admin-"+uuid.NewString()[:8], "hash", models.RoleAdmin)
	must(err)
	token := auth.NewToken()
	must(st.CreateSession(ctx, admin.ID, auth.Hash(token), time.Now().Add(time.Hour)))
	enrollTok := "enroll-" + uuid.NewString()
	_, err = st.CreateEnrollToken(ctx, enrollTok, "check-failure-task", 10, nil, nil, nil, "")
	must(err)

	h := hub.New()
	cfg := &config.Config{APIRateLimit: 100000, SettingsEncryptionKey: "synthetic-check-failure-e2e-key"}
	js := jobs.New(st, h).WithSettings(cfg)
	sched := scheduler.New(st, h, js, nil)
	srv := New(cfg, st, h, js, remote.NewManager(st, h, "", "", "", false, false), remote.NewRelay(),
		ai.NewEngine(ai.NewClient("", "", ""), st, js, nil, cfg), sched, nil)
	ts := httptest.NewServer(srv.Router())
	defer ts.Close()

	call := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, method, ts.URL+path, rdr)
		must(err)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		must(err)
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, resp.StatusCode, raw, want)
		}
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		return out
	}

	// ---- The device enrolls over the agent WebSocket ----
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/agent", nil)
	must(err)
	// Closed before ts.Close (deferred earlier, so run later) waits on it.
	defer conn.Close()
	send := func(kind string, msg any) {
		t.Helper()
		data, _ := json.Marshal(msg)
		frame, _ := json.Marshal(protocol.Envelope{Type: kind, Data: data})
		must(conn.WriteMessage(websocket.TextMessage, frame))
	}
	frames := make(chan protocol.Envelope, 64)
	readErr := make(chan error, 1)
	_, pub, err := e2e.GenerateKeyPair()
	must(err)
	send(protocol.MsgRegister, protocol.RegisterReq{EnrollToken: enrollTok, Hostname: "spooler-host", OS: "linux", Arch: "amd64",
		Version: models.MinAgentVersionExecutionMode, DevicePublicKey: pub})
	go func() {
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				readErr <- err
				close(frames)
				return
			}
			var env protocol.Envelope
			if json.Unmarshal(raw, &env) == nil {
				frames <- env
			}
		}
	}()
	// next returns the next frame of the given type, failing on any job frame
	// that is not asked for: a task must never start unexpectedly.
	next := func(kind string) protocol.Envelope {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case env, ok := <-frames:
				if !ok {
					t.Fatalf("agent connection closed waiting for %s: %v", kind, <-readErr)
				}
				if env.Type == kind {
					return env
				}
				if env.Type == protocol.MsgJob {
					t.Fatalf("unexpected job while waiting for %s: %s", kind, env.Data)
				}
			case <-deadline:
				t.Fatalf("no %s frame", kind)
			}
		}
	}
	var reg protocol.RegisterResp
	must(json.Unmarshal(next(protocol.MsgRegistered).Data, &reg))
	agentID := reg.AgentID
	if agentID == "" {
		t.Fatal("no agent id")
	}

	// settle waits until the server has handled every frame the device sent
	// before it: a repeated job result is acknowledged again, and the agent
	// connection handles frames in order.
	settle := func(jobID string) {
		t.Helper()
		send(protocol.MsgJobResult, protocol.JobResultMsg{JobID: jobID, Success: true, Stdout: "cups restarted"})
		for {
			var ack protocol.JobResultAckMsg
			must(json.Unmarshal(next(protocol.MsgJobResultAck).Data, &ack))
			if ack.JobID == jobID {
				return
			}
		}
	}
	// ---- A person links a task to a check on the device ----
	checkID := call(http.MethodPost, "/api/checks", map[string]any{
		"agent_id": agentID, "type": models.CheckScript, "name": "Spooler running",
		"config":       map[string]any{"shell": "bash", "script": "systemctl is-active cups"},
		"interval_sec": 60, "timeout_sec": 30, "failure_count": 1, "recovery_count": 1,
	}, http.StatusCreated)["id"].(string)
	result := func(exit float64, output string) {
		t.Helper()
		send(protocol.MsgCheckResult, protocol.CheckResultMsg{CheckID: checkID, Value: &exit, Output: output})
	}
	task := call(http.MethodPost, "/api/tasks", map[string]any{
		"name": "Restart Spooler", "shell": "bash", "script": "systemctl restart cups",
		"schedule_kind": models.ScheduleCheckFailure, "trigger_check_ids": []string{checkID}, "timeout_sec": 120,
	}, http.StatusCreated)
	taskID := task["id"].(string)
	if task["enabled"] != true || task["trigger_cooldown_sec"] != float64(900) || task["trigger_max_runs"] != float64(3) || task["trigger_on_warning"] != false {
		t.Fatalf("task = %v", task)
	}
	listed, _ := json.Marshal(call(http.MethodGet, "/api/tasks?agent_id="+agentID, nil, http.StatusOK))
	if !strings.Contains(string(listed), taskID) {
		t.Fatalf("the device's tasks miss the task: %s", listed)
	}
	if got := call(http.MethodGet, "/api/tasks/"+taskID+"/targets", nil, http.StatusOK)["count"]; got != float64(1) {
		t.Fatalf("targets = %v, want the one device its check applies to", got)
	}
	call(http.MethodPost, "/api/tasks/"+taskID+"/run", nil, http.StatusConflict)

	// ---- A warning starts nothing; the failure runs the task there ----
	result(1, "cups is degraded")
	result(2, "cups is inactive\nsince 10:02")
	var job protocol.JobMsg
	must(json.Unmarshal(next(protocol.MsgJob).Data, &job))
	if job.Script != "systemctl restart cups" || job.Shell != "bash" || job.TimeoutSec != 120 {
		t.Fatalf("job = %+v", job)
	}
	alertID := job.Vars["RMM_ALERT_ID"]
	for name, want := range map[string]string{
		"RMM_CHECK_ID": checkID, "RMM_CHECK_NAME": "Spooler running", "RMM_CHECK_TYPE": models.CheckScript,
		"RMM_CHECK_STATUS": models.CheckFailing, "RMM_CHECK_OUTPUT": "cups is inactive since 10:02", "RMM_AGENT_ID": agentID,
	} {
		if job.Vars[name] != want {
			t.Errorf("%s = %q, want %q", name, job.Vars[name], want)
		}
	}
	if _, err := uuid.Parse(alertID); err != nil {
		t.Fatalf("RMM_ALERT_ID = %q", alertID)
	}

	// The job is the task's, created by the scheduler, on this device.
	got := call(http.MethodGet, "/api/jobs/"+job.JobID, nil, http.StatusOK)
	if got["task_id"] != taskID || got["agent_id"] != agentID || got["created_by"] != "scheduler" || got["requires_approval"] == true {
		t.Fatalf("job = %v", got)
	}

	// ---- The same alert never runs it again; the result is recorded ----
	result(2, "cups is still inactive")
	settle(job.JobID)
	got = call(http.MethodGet, "/api/jobs/"+job.JobID, nil, http.StatusOK)
	if got["status"] != models.JobCompleted || got["stdout"] != "cups restarted" {
		t.Fatalf("job after its result = %v", got)
	}

	// ---- The alert's timeline links the job; the audit names the scheduler ----
	alerts, _ := json.Marshal(call(http.MethodGet, "/api/alerts?agent_id="+agentID+"&status=open", nil, http.StatusOK)["alerts"])
	if !strings.Contains(string(alerts), alertID) || !strings.Contains(string(alerts), checkID) {
		t.Fatalf("open alerts = %s, want %s for %s", alerts, alertID, checkID)
	}
	detail := call(http.MethodGet, "/api/alerts/"+alertID, nil, http.StatusOK)
	var runs []map[string]any
	for _, e := range detail["events"].([]any) {
		if ev := e.(map[string]any); ev["event_type"] == models.AlertEventTaskRun {
			runs = append(runs, ev)
		}
	}
	if len(runs) != 1 {
		t.Fatalf("task_run events = %v, want one", runs)
	}
	meta := runs[0]["metadata"].(map[string]any)
	if meta["job_id"] != job.JobID || meta["task_id"] != taskID || meta["outcome"] != models.CheckRunStarted ||
		!strings.Contains(runs[0]["message"].(string), "Restart Spooler") {
		t.Fatalf("task_run event = %v", runs[0])
	}
	entries, _, err := st.ListAudit(ctx, store.AuditFilter{Action: "task.check_failure_run", Target: taskID, Limit: 10})
	must(err)
	if len(entries) != 1 || entries[0].Actor != "scheduler" {
		t.Fatalf("audit = %+v", entries)
	}
	var audited map[string]any
	must(json.Unmarshal(entries[0].Detail, &audited))
	if audited["automatic"] != true || audited["outcome"] != models.CheckRunStarted || audited["job"] != job.JobID ||
		audited["alert"] != alertID || audited["check"] != checkID || audited["agent"] != agentID {
		t.Fatalf("audit detail = %s", entries[0].Detail)
	}

	// ---- It recovers, fails again within the cooldown: nothing starts ----
	result(0, "cups is active")
	result(2, "cups is inactive again")
	settle(job.JobID)
	// The first alert is resolved; the new failure opens a new alert that
	// points back to it.
	open := call(http.MethodGet, "/api/alerts?agent_id="+agentID+"&status=open", nil, http.StatusOK)["alerts"].([]any)
	if len(open) != 1 {
		t.Fatalf("after the recovery and a new failure, open alerts = %v, want one", open)
	}
	if reopened := open[0].(map[string]any); reopened["id"] == alertID || reopened["source_id"] != checkID ||
		reopened["reopened_from"] != alertID {
		t.Fatalf("after the recovery and a new failure, open alert = %v, want a new alert from %s", reopened, alertID)
	}
	entries, _, err = st.ListAudit(ctx, store.AuditFilter{Action: "task.check_failure_run", Target: taskID, Limit: 10})
	must(err)
	if len(entries) != 1 {
		t.Fatalf("the cooldown let the task run again: %+v", entries)
	}
}
