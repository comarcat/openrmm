package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
	"github.com/p1ngu/rmm/internal/scriptvars"
	"github.com/p1ngu/rmm/internal/store"
)

// checkRunJobStore is the variable store plus the check runs of tasks that
// run on check failure (#350).
type checkRunJobStore struct {
	*variableStore
	runs    map[string]*models.TaskCheckRun // by job id, once linked
	pending map[string]*models.TaskCheckRun // by run id
	linkErr error
	readErr error
	// sentAtLink is how many frames had been sent when the job was linked.
	sentAtLink int
	sender     *variableSender
}

func (f *checkRunJobStore) CreateJobForCheckRun(ctx context.Context, j *models.Job, runID string) (*models.Job, error) {
	if f.linkErr != nil {
		return nil, f.linkErr
	}
	run, ok := f.pending[runID]
	if !ok {
		return nil, store.ErrNotFound
	}
	created, err := f.CreateJob(ctx, j)
	if err != nil {
		return nil, err
	}
	f.sentAtLink = len(f.sender.frames)
	id := created.ID
	run.JobID = &id
	f.runs[id] = run
	return created, nil
}

func (f *checkRunJobStore) CheckRunForJob(_ context.Context, jobID string) (*models.TaskCheckRun, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	run, ok := f.runs[jobID]
	if !ok {
		return nil, store.ErrNotFound
	}
	return run, nil
}

func checkRunService() (*Service, *checkRunJobStore, *variableSender) {
	svc, vs, sender := variableService()
	vs.versions["a1"] = models.MinAgentVersionExecutionMode
	fs := &checkRunJobStore{variableStore: vs, runs: map[string]*models.TaskCheckRun{}, pending: map[string]*models.TaskCheckRun{
		"run-1": {ID: "run-1", TaskID: "task-1", CheckID: "check-1", AgentID: "a1", AlertID: "alert-1", Outcome: models.CheckRunStarted,
			CheckName: "Spooler running", CheckType: models.CheckScript, CheckStatus: models.CheckFailing, CheckOutput: "Spooler is stopped"},
	}, sender: sender}
	svc.store = fs
	return svc, fs, sender
}

func sentJob(t *testing.T, frame []byte) protocol.JobMsg {
	t.Helper()
	var env protocol.Envelope
	if err := json.Unmarshal(frame, &env); err != nil {
		t.Fatal(err)
	}
	if env.Type != protocol.MsgJob {
		t.Fatalf("frame type = %s, want job", env.Type)
	}
	var msg protocol.JobMsg
	if err := json.Unmarshal(env.Data, &msg); err != nil {
		t.Fatal(err)
	}
	return msg
}

// The job is linked to its run before it is sent, so the frame the device
// gets already carries the check it is for, next to the device built-ins.
func TestRunForCheckRunLinksBeforeSendingAndCarriesTheCheck(t *testing.T) {
	ctx := context.Background()
	svc, fs, sender := checkRunService()
	task := "task-1"
	j, err := svc.RunForCheckRun(ctx, "a1", "bash", "systemctl restart cups", "task: Restart Spooler", &task, 120, "", nil, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != models.JobSent || j.RequiresApproval || j.CreatedBy != "scheduler" || j.TaskID == nil || *j.TaskID != task || j.TimeoutSec != 120 {
		t.Fatalf("job = %+v", j)
	}
	if got := fs.runs[j.ID]; got == nil || got.ID != "run-1" {
		t.Fatalf("job %s not linked to run-1: %+v", j.ID, fs.runs)
	}
	if fs.sentAtLink != 0 {
		t.Fatalf("the job was linked after %d frame(s) were sent", fs.sentAtLink)
	}
	if len(sender.frames) != 1 {
		t.Fatalf("frames = %d, want 1", len(sender.frames))
	}
	msg := sentJob(t, sender.frames[0])
	want := map[string]string{
		"RMM_CHECK_ID": "check-1", "RMM_CHECK_NAME": "Spooler running", "RMM_CHECK_TYPE": models.CheckScript,
		"RMM_CHECK_STATUS": models.CheckFailing, "RMM_CHECK_OUTPUT": "Spooler is stopped", "RMM_ALERT_ID": "alert-1",
		"RMM_AGENT_ID": "a1",
	}
	for name, value := range want {
		if msg.Vars[name] != value {
			t.Errorf("%s = %q, want %q", name, msg.Vars[name], value)
		}
	}
	if len(msg.SecretVars) != 0 {
		t.Fatalf("check variables marked secret: %v", msg.SecretVars)
	}
	if detail := fs.auditDetail["job.automated"]; !strings.Contains(detail, `"check_run":"run-1"`) {
		t.Fatalf("job.automated audit does not name the run: %s", detail)
	}
}

// Without a run, or without a store that keeps runs, nothing is created.
func TestRunForCheckRunRefusesWithoutARun(t *testing.T) {
	ctx := context.Background()
	task := "task-1"
	svc, fs, sender := checkRunService()
	if _, err := svc.RunForCheckRun(ctx, "a1", "bash", "echo", "task: x", &task, 60, "", nil, ""); err == nil {
		t.Fatal("a run without a check run was accepted")
	}
	plain, plainStore, plainSender := newSvc()
	if _, err := plain.RunForCheckRun(ctx, "a1", "bash", "echo", "task: x", &task, 60, "", nil, "run-1"); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("a store without check runs: %v", err)
	}
	if len(fs.jobs) != 0 || len(sender.frames) != 0 || len(plainStore.jobs) != 0 || plainSender.calls != 0 {
		t.Fatal("a refused run created or sent a job")
	}
}

// A job that cannot be linked is never created or sent: creating and linking
// happen in one atomic transaction so reconnects never see an unlinked job.
func TestRunForCheckRunFailsTheJobItCannotLink(t *testing.T) {
	ctx := context.Background()
	svc, fs, sender := checkRunService()
	fs.linkErr = errors.New("DB unavailable")
	task := "task-1"
	if _, err := svc.RunForCheckRun(ctx, "a1", "bash", "echo", "task: x", &task, 60, "", nil, "run-1"); err == nil || !strings.Contains(err.Error(), "link") {
		t.Fatalf("link failure: %v", err)
	}
	if len(sender.frames) != 0 {
		t.Fatal("an unlinked job was sent")
	}
	if len(fs.jobs) != 0 {
		t.Fatalf("jobs = %d, want 0 when atomic create+link fails", len(fs.jobs))
	}
	if fs.hasAudit("job.automated") {
		t.Fatal("an unlinked job was audited as started")
	}
}

// RunForCheckRun keeps what every automated run refuses.
func TestRunForCheckRunRefusesWhatAnAutomatedRunRefuses(t *testing.T) {
	ctx := context.Background()
	task := "task-1"
	for name, run := range map[string]func(*Service) error{
		"pending library script": func(s *Service) error {
			_, err := s.RunForCheckRun(ctx, "a1", "bash", "echo", "task: x", &task, 60, "", &models.Script{ID: "s1", Shell: "bash", Body: "echo", Pending: true}, "run-1")
			return err
		},
		"unknown shell": func(s *Service) error {
			_, err := s.RunForCheckRun(ctx, "a1", "zsh", "echo", "task: x", &task, 60, "", nil, "run-1")
			return err
		},
		"timeout out of range": func(s *Service) error {
			_, err := s.RunForCheckRun(ctx, "a1", "bash", "echo", "task: x", &task, 1, "", nil, "run-1")
			return err
		},
	} {
		svc, fs, sender := checkRunService()
		if err := run(svc); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if len(fs.runs) != 0 || len(sender.frames) != 0 {
			t.Errorf("%s: linked or sent a job", name)
		}
	}
}

// Only a job a check failure started carries check variables; a lookup that
// fails stops the dispatch instead of sending the script without them.
func TestCheckVariablesOnlyForTheRunsOwnJob(t *testing.T) {
	ctx := context.Background()
	task := "task-1"

	svc, fs, sender := checkRunService()
	if _, err := svc.RunAutomatedWithTimeout(ctx, "a1", "bash", "echo", "task: scheduled", &task, 60, ""); err != nil {
		t.Fatal(err)
	}
	msg := sentJob(t, sender.frames[0])
	for name := range msg.Vars {
		if strings.HasPrefix(name, "RMM_CHECK_") || name == "RMM_ALERT_ID" {
			t.Fatalf("a scheduled run got %s", name)
		}
	}
	if msg.Vars["RMM_AGENT_ID"] != "a1" {
		t.Fatal("a scheduled run lost the device built-ins")
	}
	if len(fs.runs) != 0 {
		t.Fatal("a scheduled run was linked to a check run")
	}

	svc, fs, sender = checkRunService()
	fs.readErr = errors.New("DB unavailable")
	j, err := svc.RunAutomatedWithTimeout(ctx, "a1", "bash", "echo", "task: scheduled", &task, 60, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(sender.frames) != 0 {
		t.Fatal("sent a task's job without knowing whether a check started it")
	}
	if got := fs.jobs[j.ID]; got.Status != models.JobFailed || !strings.Contains(got.Stderr, "DB unavailable") {
		t.Fatalf("job = %+v", got)
	}
}

// A CMD script and an agent older than script variables get the job without
// any variables, check ones included, as with every other variable.
func TestCheckVariablesFollowTheVariableRules(t *testing.T) {
	ctx := context.Background()
	task := "task-1"

	svc, _, sender := checkRunService()
	if _, err := svc.RunForCheckRun(ctx, "a1", "cmd", "net start spooler", "task: x", &task, 60, "", nil, "run-1"); err != nil {
		t.Fatal(err)
	}
	if msg := sentJob(t, sender.frames[0]); len(msg.Vars) != 0 {
		t.Fatalf("a CMD script got variables: %v", msg.Vars)
	}

	svc, fs, sender := checkRunService()
	fs.versions["a1"] = "0.10.9"
	if _, err := svc.RunForCheckRun(ctx, "a1", "bash", "echo", "task: x", &task, 60, models.ExecElevated, nil, "run-1"); err != nil {
		t.Fatal(err)
	}
	if msg := sentJob(t, sender.frames[0]); len(msg.Vars) != 0 {
		t.Fatalf("an agent before %s got variables: %v", models.MinAgentVersionScriptVars, msg.Vars)
	}

	// An agent on 0.11.0..0.13.x still gets device built-ins, but NOT
	// RMM_CHECK_* / RMM_ALERT_ID, because its varEnv rejects those names.
	svc, fs, sender = checkRunService()
	fs.versions["a1"] = "0.13.2"
	if _, err := svc.RunForCheckRun(ctx, "a1", "bash", "echo", "task: x", &task, 60, models.ExecElevated, nil, "run-1"); err != nil {
		t.Fatal(err)
	}
	msg := sentJob(t, sender.frames[0])
	if msg.Vars["RMM_AGENT_ID"] != "a1" {
		t.Fatalf("0.13.2 agent lost device built-ins: %v", msg.Vars)
	}
	for name := range msg.Vars {
		if strings.HasPrefix(name, "RMM_CHECK_") || name == "RMM_ALERT_ID" {
			t.Fatalf("0.13.2 agent got unsupported check variable %s", name)
		}
	}
}

// If a pending check-failure job's run row disappears while the device is
// offline (e.g. check or task deleted), dispatch fails closed instead of
// executing the remediation script without its check context.
func TestPendingCheckFailureJobFailsClosedIfRunDeleted(t *testing.T) {
	ctx := context.Background()
	svc, fs, sender := checkRunService()
	sender.offline = true
	task := "task-1"
	j, err := svc.RunForCheckRun(ctx, "a1", "bash", "echo", "task: x", &task, 60, "", nil, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != models.JobPending || len(sender.frames) != 0 {
		t.Fatalf("offline job = %+v, frames = %d", j, len(sender.frames))
	}
	delete(fs.runs, j.ID)
	sender.offline = false
	svc.DispatchPending(ctx, "a1")
	if len(sender.frames) != 0 {
		t.Fatal("dispatched a check-failure job whose check run was deleted")
	}
	if got := fs.jobs[j.ID]; got.Status != models.JobFailed || !strings.Contains(got.Stderr, "no longer exists") {
		t.Fatalf("job after deleted run = %+v", got)
	}
}

// attachVars re-checks ValidEnvironmentSize after adding RMM_CHECK_* built-ins.
func TestCheckBuiltinsRespectEnvironmentSizeBudget(t *testing.T) {
	ctx := context.Background()
	svc, fs, sender := checkRunService()
	fs.secret = strings.Repeat("s", scriptvars.MaxEnvironmentBytes-100)
	task := "task-1"
	sc := &models.Script{ID: "s1", Shell: "bash", Body: "echo", Variables: []string{"BIG"}}
	j, err := svc.RunForCheckRun(ctx, "a1", "bash", "echo", "task: x", &task, 60, "", sc, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(sender.frames) != 0 {
		t.Fatal("dispatched an environment exceeding MaxEnvironmentBytes")
	}
	if got := fs.jobs[j.ID]; got.Status != models.JobFailed || !strings.Contains(got.Stderr, "payload budget") {
		t.Fatalf("oversized job = %+v", got)
	}
}

// The output a check reported reaches the script as one bounded line, as the
// scheduler stores it.
func TestCheckOutputReachesTheScriptAsOneLine(t *testing.T) {
	ctx := context.Background()
	svc, fs, sender := checkRunService()
	fs.pending["run-1"].CheckOutput = scriptvars.OneLine("line one\r\nline two\x00‮"+strings.Repeat("x", 3000), scriptvars.MaxCheckOutputVar)
	task := "task-1"
	if _, err := svc.RunForCheckRun(ctx, "a1", "bash", "echo", "task: x", &task, 60, "", nil, "run-1"); err != nil {
		t.Fatal(err)
	}
	out := sentJob(t, sender.frames[0]).Vars["RMM_CHECK_OUTPUT"]
	if strings.ContainsAny(out, "\r\n\x00‮") || len([]rune(out)) > scriptvars.MaxCheckOutputVar || !strings.HasPrefix(out, "line one line two") {
		t.Fatalf("RMM_CHECK_OUTPUT = %q", out)
	}
	if err := scriptvars.ValidValue(false, out); err != nil {
		t.Fatalf("RMM_CHECK_OUTPUT is not a valid variable value: %v", err)
	}
}
