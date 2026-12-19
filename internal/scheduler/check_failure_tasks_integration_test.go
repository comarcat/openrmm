package scheduler

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/p1ngu/rmm/internal/config"
	"github.com/p1ngu/rmm/internal/hub"
	"github.com/p1ngu/rmm/internal/jobs"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
	"github.com/p1ngu/rmm/internal/scriptvars"
	"github.com/p1ngu/rmm/internal/store"
	"github.com/p1ngu/rmm/internal/store/storetest"
)

// checkTaskFixture is one connected device with a script check (exit 1 is a
// warning, 2 a failure; failure count 2) and a task that runs when it fails.
type checkTaskFixture struct {
	t      *testing.T
	ctx    context.Context
	st     *store.Store
	s      *Scheduler
	agent  *models.Agent
	frames chan []byte
	check  *models.Check
	task   *models.Task
}

func newCheckTaskFixture(t *testing.T, onWarning bool) *checkTaskFixture {
	t.Helper()
	url := os.Getenv("RMM_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RMM_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	st := storetest.NewSchema(t, "check_failure_tasks", url)
	live := hub.New()
	js := jobs.New(st, live).WithSettings(&config.Config{SettingsEncryptionKey: "synthetic-check-failure-task-key"})
	f := &checkTaskFixture{t: t, ctx: ctx, st: st, s: New(st, live, js, nil)}
	var err error
	if f.agent, err = st.CreateAgent(ctx, "check-task-agent", "linux", "amd64", models.MinAgentVersionExecutionMode, "hash", nil, nil); err != nil {
		t.Fatal(err)
	}
	f.frames = live.Add(f.agent.ID, func() {})
	if f.check, err = st.CreateCheck(ctx, &models.Check{Attachments: models.OnAgent(&f.agent.ID), Type: models.CheckScript,
		Name: "Spooler running", Config: json.RawMessage(`{"shell":"bash","script":"exit 2"}`), Enabled: true,
		IntervalSec: 60, TimeoutSec: 30, FailureCount: 2, RecoveryCount: 1}); err != nil {
		t.Fatal(err)
	}
	if f.task, err = st.CreateTask(ctx, &models.Task{Name: "Restart Spooler", Shell: models.ShellBash, Script: "echo fix",
		ScheduleKind: models.ScheduleCheckFailure, TriggerCheckIDs: []string{f.check.ID}, TriggerOnWarning: onWarning,
		Enabled: true, TimeoutSec: 60}); err != nil {
		t.Fatal(err)
	}
	return f
}

// result reports one check result the way an agent before execution ids does.
func (f *checkTaskFixture) result(exitCode float64, output string) {
	f.t.Helper()
	v := exitCode
	if _, err := f.s.OnCheckResult(f.ctx, f.agent.ID, protocol.CheckResultMsg{CheckID: f.check.ID, Value: &v, Output: output}); err != nil {
		f.t.Fatal(err)
	}
}

// jobs drains the frames sent to the device and returns the jobs among them.
func (f *checkTaskFixture) jobs() []protocol.JobMsg {
	f.t.Helper()
	var out []protocol.JobMsg
	for {
		select {
		case frame := <-f.frames:
			var env protocol.Envelope
			if err := json.Unmarshal(frame, &env); err != nil {
				f.t.Fatal(err)
			}
			if env.Type != protocol.MsgJob {
				continue
			}
			var msg protocol.JobMsg
			if err := json.Unmarshal(env.Data, &msg); err != nil {
				f.t.Fatal(err)
			}
			out = append(out, msg)
		default:
			return out
		}
	}
}

func (f *checkTaskFixture) taskRunEvents(alertID string) []models.AlertEvent {
	f.t.Helper()
	events, err := f.st.ListAlertEvents(f.ctx, alertID)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []models.AlertEvent
	for _, e := range events {
		if e.EventType == models.AlertEventTaskRun {
			out = append(out, e)
		}
	}
	return out
}

func TestCheckFailureTaskRunsOnceOnTheFailingDeviceIntegration(t *testing.T) {
	f := newCheckTaskFixture(t, false)
	f.result(2, "Spooler: stopped")
	if got := f.jobs(); len(got) != 0 {
		t.Fatalf("the task ran before the check reached its failure count: %+v", got)
	}
	f.result(2, "Spooler: stopped\nlast error 1053")
	sent := f.jobs()
	if len(sent) != 1 {
		t.Fatalf("jobs sent = %d, want 1", len(sent))
	}
	job, err := f.st.GetJob(f.ctx, sent[0].JobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.TaskID == nil || *job.TaskID != f.task.ID || job.AgentID != f.agent.ID || job.RequiresApproval || job.Script != "echo fix" {
		t.Fatalf("job = %+v, want the task's script on the failing device", job)
	}
	run, err := f.st.CheckRunForJob(f.ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Outcome != models.CheckRunStarted || run.CheckID != f.check.ID || run.TaskID != f.task.ID {
		t.Fatalf("run = %+v", run)
	}
	vars := sent[0].Vars
	want := map[string]string{
		scriptvars.BuiltinCheckID:     f.check.ID,
		scriptvars.BuiltinCheckName:   "Spooler running",
		scriptvars.BuiltinCheckType:   models.CheckScript,
		scriptvars.BuiltinCheckStatus: models.CheckFailing,
		scriptvars.BuiltinCheckOutput: "Spooler: stopped last error 1053",
		scriptvars.BuiltinAlertID:     run.AlertID,
		scriptvars.BuiltinAgentID:     f.agent.ID,
	}
	for name, value := range want {
		if vars[name] != value {
			t.Errorf("%s = %q, want %q", name, vars[name], value)
		}
	}
	if events := f.taskRunEvents(run.AlertID); len(events) != 1 || !strings.Contains(events[0].Message, "started") {
		t.Fatalf("alert timeline = %+v, want the task's start", events)
	}

	// The same incident does not start it again, even after its run ended.
	if err := f.st.SetJobResult(f.ctx, job.ID, models.JobCompleted, 0, "", ""); err != nil {
		t.Fatal(err)
	}
	f.result(2, "Spooler: stopped")
	f.result(2, "Spooler: stopped")
	if got := f.jobs(); len(got) != 0 {
		t.Fatalf("the task ran again for the same alert: %+v", got)
	}

	// A new incident inside the cooldown waits: no job and no decision yet.
	f.result(0, "Spooler: running")
	f.result(2, "Spooler: stopped")
	f.result(2, "Spooler: stopped")
	if got := f.jobs(); len(got) != 0 {
		t.Fatalf("the task ran inside its cooldown: %+v", got)
	}
}

// A warning starts nothing unless the task asks for it, and the escalation of
// the same alert to failing then starts the task once.
func TestCheckFailureTaskWarningAndEscalationIntegration(t *testing.T) {
	f := newCheckTaskFixture(t, false)
	f.result(1, "queue slow")
	f.result(1, "queue slow")
	if got := f.jobs(); len(got) != 0 {
		t.Fatalf("a warning started the task: %+v", got)
	}
	f.result(2, "Spooler: stopped")
	sent := f.jobs()
	if len(sent) != 1 || sent[0].Vars[scriptvars.BuiltinCheckStatus] != models.CheckFailing {
		t.Fatalf("escalation to failing sent %+v, want one run", sent)
	}

	w := newCheckTaskFixture(t, true)
	w.result(1, "queue slow")
	w.result(1, "queue slow")
	sent = w.jobs()
	if len(sent) != 1 || sent[0].Vars[scriptvars.BuiltinCheckStatus] != models.CheckWarning {
		t.Fatalf("a task that runs on warning sent %+v, want one run", sent)
	}
	w.result(2, "Spooler: stopped")
	if got := w.jobs(); len(got) != 0 {
		t.Fatalf("escalating the alert it already ran for started it again: %+v", got)
	}
}

func TestCheckFailureTaskWaitsOutSuppressionIntegration(t *testing.T) {
	f := newCheckTaskFixture(t, false)
	now := time.Now()
	if err := f.st.CreateAlertSuppression(f.ctx, &models.AlertSuppression{
		Kind: models.SuppressionMaintenance, ScopeType: models.ScopeAgent, ScopeID: f.agent.ID,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour), Reason: "planned work", CreatedBy: "operator",
	}); err != nil {
		t.Fatal(err)
	}
	f.result(2, "Spooler: stopped")
	f.result(2, "Spooler: stopped")
	f.result(2, "Spooler: stopped")
	if got := f.jobs(); len(got) != 0 {
		t.Fatalf("the task ran in a maintenance window: %+v", got)
	}
}

// A timeout that counts as a failure opens the alert but starts nothing; the
// next real failure of the same incident does.
func TestCheckFailureTaskIgnoresTimeoutsIntegration(t *testing.T) {
	f := newCheckTaskFixture(t, false)
	now := time.Now()
	run := func(at time.Time, exitCode float64, timedOut bool) {
		t.Helper()
		f.s.dispatchChecks(f.ctx, f.agent.ID, nil, nil, at)
		var executionID string
	frames:
		for {
			select {
			case frame := <-f.frames:
				var env protocol.Envelope
				if err := json.Unmarshal(frame, &env); err != nil {
					t.Fatal(err)
				}
				if env.Type != protocol.MsgRunCheck {
					continue
				}
				var msg protocol.RunCheckMsg
				if err := json.Unmarshal(env.Data, &msg); err != nil {
					t.Fatal(err)
				}
				executionID = msg.ExecutionID
				break frames
			default:
				break frames
			}
		}
		if executionID == "" {
			t.Fatal("the check was not dispatched")
		}
		v := exitCode
		if _, err := f.s.OnCheckResult(f.ctx, f.agent.ID, protocol.CheckResultMsg{CheckID: f.check.ID,
			ExecutionID: executionID, Value: &v, Output: "timed out", TimedOut: timedOut}); err != nil {
			t.Fatal(err)
		}
	}
	run(now, 2, true)
	run(now.Add(2*time.Minute), 2, true)
	if got := f.jobs(); len(got) != 0 {
		t.Fatalf("a timeout started the task: %+v", got)
	}
	run(now.Add(4*time.Minute), 2, false)
	if got := f.jobs(); len(got) != 1 {
		t.Fatalf("jobs after a real failure = %d, want 1", len(got))
	}
}
