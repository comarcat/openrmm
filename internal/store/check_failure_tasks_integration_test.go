package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/models"
)

type checkTaskStoreFixture struct {
	t     *testing.T
	ctx   context.Context
	st    *Store
	agent *models.Agent
	check *models.Check
	task  *models.Task
}

func newCheckTaskStoreFixture(t *testing.T) *checkTaskStoreFixture {
	t.Helper()
	url := os.Getenv("RMM_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RMM_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	f := &checkTaskStoreFixture{t: t, ctx: ctx, st: newIsolatedStore(t, "check_failure_tasks", url)}
	var err error
	if f.agent, err = f.st.CreateAgent(ctx, "SRV-"+uuid.NewString()[:8], "windows", "amd64", models.MinAgentVersionExecutionMode, "hash-"+uuid.NewString(), nil, nil); err != nil {
		t.Fatal(err)
	}
	if f.check, err = f.st.CreateCheck(ctx, &models.Check{Attachments: models.OnAgent(&f.agent.ID), Type: models.CheckScript,
		Name: "Spooler running", Config: json.RawMessage(`{"shell":"powershell","script":"exit 2"}`), Enabled: true,
		IntervalSec: 60, TimeoutSec: 30, FailureCount: 2, RecoveryCount: 1}); err != nil {
		t.Fatal(err)
	}
	if f.task, err = f.st.CreateTask(ctx, &models.Task{Name: "Restart Spooler", Shell: models.ShellPowerShell,
		Script: "Restart-Service Spooler", ScheduleKind: models.ScheduleCheckFailure,
		TriggerCheckIDs: []string{f.check.ID}, Enabled: true, TimeoutSec: 60}); err != nil {
		t.Fatal(err)
	}
	return f
}

// alert opens an alert for the check on the device.
func (f *checkTaskStoreFixture) alert() *models.Alert {
	f.t.Helper()
	aid, cid := f.agent.ID, f.check.ID
	tr, err := f.st.ObserveAlert(f.ctx, AlertObservation{AgentID: &aid, SourceType: models.AlertSourceCheck, SourceID: &cid,
		ConditionKey: "health", Severity: models.SeverityError, Message: "failing", RuleID: &cid,
		ObservationID: uuid.NewString()})
	if err != nil {
		f.t.Fatal(err)
	}
	return &tr.Alert
}

func (f *checkTaskStoreFixture) resolve() {
	f.t.Helper()
	cid, aid := f.check.ID, f.agent.ID
	if _, err := f.st.ResolveAlertSource(f.ctx, models.AlertSourceCheck, &cid, &aid, "system", "automatic", "recovered", time.Now()); err != nil {
		f.t.Fatal(err)
	}
}

func (f *checkTaskStoreFixture) claim(alert *models.Alert, cooldownSec, maxRuns int) (*models.TaskCheckRun, bool) {
	f.t.Helper()
	run, decided, err := f.st.ClaimCheckRun(f.ctx, CheckRunClaim{TaskID: f.task.ID, TaskName: f.task.Name,
		CheckID: f.check.ID, AgentID: f.agent.ID, Alert: alert, CheckName: f.check.Name, CheckType: f.check.Type,
		CheckStatus: models.CheckFailing, CheckOutput: "stopped", CooldownSec: cooldownSec, MaxRuns: maxRuns})
	if err != nil {
		f.t.Fatal(err)
	}
	return run, decided
}

// age moves every decision of the fixture's task back in time.
func (f *checkTaskStoreFixture) age(by time.Duration) {
	f.t.Helper()
	if _, err := f.st.pool.Exec(f.ctx, `UPDATE task_check_runs SET created_at = created_at - make_interval(secs => $2) WHERE task_id=$1`,
		f.task.ID, by.Seconds()); err != nil {
		f.t.Fatal(err)
	}
}

func TestCheckFailureTaskStorageIntegration(t *testing.T) {
	f := newCheckTaskStoreFixture(t)
	got, err := f.st.GetTask(f.ctx, f.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.TriggerCheckIDs) != 1 || got.TriggerCheckIDs[0] != f.check.ID || len(got.Attachments) != 0 ||
		got.TriggerCooldownSec != models.DefaultTriggerCooldownSec || got.TriggerMaxRuns != models.DefaultTriggerMaxRuns {
		t.Fatalf("task = %+v", got)
	}
	// An AI proposal nobody accepted does not run: it is stored switched off,
	// and the database refuses one switched on.
	proposal := func(enabled bool) error {
		_, err := f.st.CreateTask(f.ctx, &models.Task{Name: "Proposed fix", Shell: models.ShellPowerShell, Script: "fix",
			ScheduleKind: models.ScheduleCheckFailure, TriggerCheckIDs: []string{f.check.ID}, Enabled: enabled, TimeoutSec: 60,
			ProposedBy: "ai:assistant"})
		return err
	}
	if err := proposal(false); err != nil {
		t.Fatal(err)
	}
	if proposal(true) == nil {
		t.Fatal("an unreviewed proposal was stored switched on")
	}
	if tasks, err := f.st.CheckFailureTasks(f.ctx, f.check.ID); err != nil || len(tasks) != 1 || tasks[0].ID != f.task.ID {
		t.Fatalf("tasks for the check = %+v, %v", tasks, err)
	}
	// The device lists it with its own tasks.
	if tasks, err := f.st.ListTasks(f.ctx, f.agent.ID, ""); err != nil || len(tasks) != 2 {
		t.Fatalf("tasks of the device = %+v, %v", tasks, err)
	}
	// It runs where its checks fail: no targets of its own, no copy for one.
	if err := f.st.AttachTask(f.ctx, f.task.ID, models.Attachment{AgentID: &f.agent.ID}); !errors.Is(err, ErrConflict) {
		t.Fatalf("attach = %v, want a conflict", err)
	}
	if _, err := f.st.CopyTaskFor(f.ctx, f.task.ID, models.Attachment{AgentID: &f.agent.ID}, "operator"); err == nil {
		t.Fatal("copied a task that runs on check failure for a device")
	}
	if targets, err := f.st.AgentIDsForTaskTriggers(f.ctx, f.task.ID); err != nil || len(targets) != 1 || targets[0] != f.agent.ID {
		t.Fatalf("devices it can run on = %v, %v", targets, err)
	}
	if atts, err := f.st.TaskTriggerAttachments(f.ctx, f.task.ID); err != nil || len(atts) != 1 || atts[0].AgentID == nil || *atts[0].AgentID != f.agent.ID {
		t.Fatalf("access attachments = %+v, %v", atts, err)
	}

	// An update replaces its checks and limits.
	other, err := f.st.CreateCheck(f.ctx, &models.Check{Attachments: models.OnAgent(&f.agent.ID), Type: models.CheckScript,
		Name: "Queue length", Config: json.RawMessage(`{"shell":"powershell","script":"exit 0"}`), Enabled: true,
		IntervalSec: 60, TimeoutSec: 30, FailureCount: 1, RecoveryCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	got.TriggerCheckIDs = []string{other.ID}
	got.TriggerOnWarning, got.TriggerCooldownSec, got.TriggerMaxRuns = true, 120, 5
	if err := f.st.UpdateTask(f.ctx, got); err != nil {
		t.Fatal(err)
	}
	got, _ = f.st.GetTask(f.ctx, f.task.ID)
	if len(got.TriggerCheckIDs) != 1 || got.TriggerCheckIDs[0] != other.ID || !got.TriggerOnWarning || got.TriggerCooldownSec != 120 || got.TriggerMaxRuns != 5 {
		t.Fatalf("updated task = %+v", got)
	}
	got.TriggerCheckIDs = []string{uuid.NewString()}
	if err := f.st.UpdateTask(f.ctx, got); !errors.Is(err, ErrNotFound) {
		t.Fatalf("linking a missing check = %v, want not found", err)
	}

	// A scheduled task with targets does not turn into one without saying so,
	// and clear_targets switches it atomically in one transaction.
	scheduled, err := f.st.CreateTask(f.ctx, &models.Task{Name: "Backup", Shell: models.ShellPowerShell, Script: "backup",
		ScheduleKind: models.ScheduleInterval, IntervalSec: 300, Enabled: true, TimeoutSec: 60,
		Attachments: models.OnAgent(&f.agent.ID)})
	if err != nil {
		t.Fatal(err)
	}
	scheduled.ScheduleKind, scheduled.TriggerCheckIDs = models.ScheduleCheckFailure, []string{other.ID}
	if err := f.st.UpdateTask(f.ctx, scheduled); !errors.Is(err, ErrConflict) {
		t.Fatalf("switching a task with targets = %v, want a conflict", err)
	}
	if err := f.st.UpdateTaskClearingTargets(f.ctx, scheduled); err != nil {
		t.Fatalf("UpdateTaskClearingTargets = %v", err)
	}
	switched, err := f.st.GetTask(f.ctx, scheduled.ID)
	if err != nil || switched.ScheduleKind != models.ScheduleCheckFailure || len(switched.Attachments) != 0 || len(switched.TriggerCheckIDs) != 1 {
		t.Fatalf("switched task = %+v, %v", switched, err)
	}
	// Switching back to interval removes all task_check_triggers (no stale links).
	switched.ScheduleKind, switched.IntervalSec, switched.TriggerCheckIDs = models.ScheduleInterval, 300, nil
	if err := f.st.UpdateTask(f.ctx, switched); err != nil {
		t.Fatalf("switching back to interval = %v", err)
	}
	switched, err = f.st.GetTask(f.ctx, scheduled.ID)
	if err != nil || len(switched.TriggerCheckIDs) != 0 {
		t.Fatalf("task after switching back to interval still has triggers: %+v, %v", switched, err)
	}

	// A check linked to an on_check_failure task cannot be converted into a server rule.
	otherCheck, err := f.st.GetCheck(f.ctx, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	otherCheck.Type, otherCheck.Config = models.CheckJobFailure, json.RawMessage(`{"mode":"alert","scope":"tasks"}`)
	if err := f.st.UpdateCheck(f.ctx, otherCheck); !errors.Is(err, ErrConflict) {
		t.Fatalf("converting triggered check to server rule = %v, want ErrConflict", err)
	}

	// Removing a check removes the link and disables an on_check_failure task
	// that has no other triggers left, without deleting the task.
	if err := f.st.DeleteCheck(f.ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	got, err = f.st.GetTask(f.ctx, f.task.ID)
	if err != nil || len(got.TriggerCheckIDs) != 0 || got.Enabled {
		t.Fatalf("task after its sole check was removed = %+v, %v", got, err)
	}
}

func TestClaimCheckRunIntegration(t *testing.T) {
	f := newCheckTaskStoreFixture(t)
	first := f.alert()
	run, decided := f.claim(first, 60, 2)
	if !decided || run.Outcome != models.CheckRunStarted || run.AlertID != first.ID || run.CheckOutput != "stopped" {
		t.Fatalf("first claim = %+v, %v", run, decided)
	}
	// The same alert has its decision: a retry finds it.
	if again, decided := f.claim(first, 60, 2); decided || again == nil || again.ID != run.ID {
		t.Fatalf("second claim for the alert = %+v, %v; want the first decision", again, decided)
	}

	// The job is created and linked atomically before it is sent, and the run
	// is found through it.
	job, err := f.st.CreateJobForCheckRun(f.ctx, &models.Job{AgentID: f.agent.ID, Type: models.JobRunScript, Shell: models.ShellPowerShell,
		Script: "Restart-Service Spooler", Status: models.JobPending, TaskID: &f.task.ID, CreatedBy: "scheduler", TimeoutSec: 60}, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !job.RequiresCheckVars {
		t.Fatal("CreateJobForCheckRun did not mark requires_check_vars")
	}
	if found, err := f.st.CheckRunForJob(f.ctx, job.ID); err != nil || found.ID != run.ID || found.JobID == nil || *found.JobID != job.ID {
		t.Fatalf("run for the job = %+v, %v", found, err)
	}
	if err := f.st.FinishCheckRun(f.ctx, run, f.task.Name, first.Severity, ""); err != nil {
		t.Fatal(err)
	}
	// Finish the active job so later claims are not held back by overlap guard.
	if err := f.st.SetJobResult(f.ctx, job.ID, models.JobCompleted, 0, "", ""); err != nil {
		t.Fatal(err)
	}

	// A new incident inside the cooldown leaves no decision.
	f.resolve()
	second := f.alert()
	if waiting, decided := f.claim(second, 60, 2); decided || waiting != nil {
		t.Fatalf("claim inside the cooldown = %+v, %v; want none", waiting, decided)
	}
	f.age(2 * time.Minute)
	if started, decided := f.claim(second, 60, 2); !decided || started.Outcome != models.CheckRunStarted {
		t.Fatalf("claim after the cooldown = %+v, %v", started, decided)
	}

	// Over the 24-hour limit the alert records why the task did not start.
	f.resolve()
	third := f.alert()
	f.age(2 * time.Minute)
	limited, decided := f.claim(third, 60, 2)
	if !decided || limited.Outcome != models.CheckRunLimit {
		t.Fatalf("claim over the limit = %+v, %v", limited, decided)
	}
	events, err := f.st.ListAlertEvents(f.ctx, third.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		found = found || e.EventType == models.AlertEventTaskRun
	}
	if !found {
		t.Fatalf("the alert does not say the task did not start: %+v", events)
	}
	// Runs older than 24 hours no longer count.
	f.resolve()
	fourth := f.alert()
	f.age(25 * time.Hour)
	if started, decided := f.claim(fourth, 60, 2); !decided || started.Outcome != models.CheckRunStarted {
		t.Fatalf("claim a day later = %+v, %v", started, decided)
	}

	// A run whose job could not be created says so.
	f.resolve()
	fifth := f.alert()
	f.age(2 * time.Minute)
	failed, _ := f.claim(fifth, 60, 5)
	if err := f.st.FinishCheckRun(f.ctx, failed, f.task.Name, fifth.Severity, "agent is revoked"); err != nil {
		t.Fatal(err)
	}
	var outcome, detail string
	if err := f.st.pool.QueryRow(f.ctx, `SELECT outcome, detail FROM task_check_runs WHERE id=$1`, failed.ID).Scan(&outcome, &detail); err != nil ||
		outcome != models.CheckRunFailed || detail != "agent is revoked" {
		t.Fatalf("failed run = %q %q, %v", outcome, detail, err)
	}
}

func TestCheckLastRunTimedOutIntegration(t *testing.T) {
	f := newCheckTaskStoreFixture(t)
	timedOut := func() bool {
		t.Helper()
		got, err := f.st.CheckLastRunTimedOut(f.ctx, f.check.ID, f.agent.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if timedOut() {
		t.Fatal("a check that never ran timed out")
	}
	execution := func(at time.Time, status, effect string) {
		t.Helper()
		if _, err := f.st.pool.Exec(f.ctx, `INSERT INTO check_executions (id, check_id, agent_id, status, dispatched_at, deadline_at, timeout_effect)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, uuid.NewString(), f.check.ID, f.agent.ID, status, at, at.Add(time.Minute), effect); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	execution(now.Add(-3*time.Minute), models.CheckExecutionCompleted, models.TimeoutEffectNone)
	execution(now.Add(-2*time.Minute), models.CheckExecutionTimedOut, models.TimeoutEffectCounted)
	if !timedOut() {
		t.Fatal("the latest run timed out and was not seen")
	}
	// A pending run has no result yet and does not decide.
	execution(now.Add(-time.Minute), models.CheckExecutionPending, models.TimeoutEffectNone)
	if !timedOut() {
		t.Fatal("a pending run hid the timeout before it")
	}
	execution(now, models.CheckExecutionCompleted, models.TimeoutEffectNone)
	if timedOut() {
		t.Fatal("a real result after the timeout still reads as a timeout")
	}
}
