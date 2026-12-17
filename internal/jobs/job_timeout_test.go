package jobs

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
	"github.com/p1ngu/rmm/internal/store"
)

func decodeDispatchedJob(t *testing.T, frames [][]byte) protocol.JobMsg {
	t.Helper()
	if len(frames) == 0 {
		t.Fatal("expected a dispatched job frame, got none")
	}
	var env protocol.Envelope
	if err := json.Unmarshal(frames[len(frames)-1], &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if env.Type != protocol.MsgJob {
		t.Fatalf("frame type = %q, want %q", env.Type, protocol.MsgJob)
	}
	var msg protocol.JobMsg
	if err := json.Unmarshal(env.Data, &msg); err != nil {
		t.Fatalf("unmarshal JobMsg: %v", err)
	}
	return msg
}

type recordingSender struct {
	sent map[string][][]byte
}

func (r *recordingSender) Send(agentID string, data []byte) bool {
	if r.sent == nil {
		r.sent = map[string][][]byte{}
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	r.sent[agentID] = append(r.sent[agentID], cp)
	return true
}

func TestJobTimeoutFlowsThroughServiceAndDispatch(t *testing.T) {
	ctx := context.Background()
	fs := newFakeStore()
	fs.agents["a1"] = true
	fs.agents["a2"] = true
	fh := &recordingSender{}
	svc := New(fs, fh)

	// 1. Default Propose uses 600s.
	jDef, err := svc.Propose(ctx, "a1", "bash", "echo 1", "default", "admin", false, "")
	if err != nil {
		t.Fatalf("default Propose: %v", err)
	}
	if jDef.TimeoutSec != models.DefaultJobTimeoutSec {
		t.Fatalf("default TimeoutSec = %d, want %d", jDef.TimeoutSec, models.DefaultJobTimeoutSec)
	}
	if got := decodeDispatchedJob(t, fh.sent["a1"]); got.TimeoutSec != models.DefaultJobTimeoutSec {
		t.Fatalf("dispatched default TimeoutSec = %d, want %d", got.TimeoutSec, models.DefaultJobTimeoutSec)
	}

	// 2. Custom Propose persists and dispatches custom timeout after approval.
	jCustom, err := svc.Propose(ctx, "a1", "bash", "backup.sh", "backup", "ai:u1", true, "", 7200)
	if err != nil {
		t.Fatalf("custom Propose: %v", err)
	}
	if jCustom.TimeoutSec != 7200 {
		t.Fatalf("custom TimeoutSec = %d, want 7200", jCustom.TimeoutSec)
	}
	if !strings.Contains(fs.auditDetail["job.propose"], `"timeout_sec":7200`) {
		t.Fatalf("audit detail missing timeout_sec: %s", fs.auditDetail["job.propose"])
	}
	if _, err := svc.Approve(ctx, jCustom.ID, "admin"); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if got := decodeDispatchedJob(t, fh.sent["a1"]); got.JobID != jCustom.ID || got.TimeoutSec != 7200 {
		t.Fatalf("approved dispatch = %+v, want JobID=%s TimeoutSec=7200", got, jCustom.ID)
	}

	// 3. RunAutomatedWithTimeout forwards the task's timeout onto the job and wire frame.
	tid := "task-1"
	jTask, err := svc.RunAutomatedWithTimeout(ctx, "a2", "bash", "pg_dump", "task: Nightly backup", &tid, 14400, "")
	if err != nil {
		t.Fatalf("RunAutomatedWithTimeout: %v", err)
	}
	if jTask.TimeoutSec != 14400 {
		t.Fatalf("task job TimeoutSec = %d, want 14400", jTask.TimeoutSec)
	}
	if got := decodeDispatchedJob(t, fh.sent["a2"]); got.JobID != jTask.ID || got.TimeoutSec != 14400 {
		t.Fatalf("task dispatch = %+v, want JobID=%s TimeoutSec=14400", got, jTask.ID)
	}

	// 4. ProposeBulk carries custom timeout to every job in the batch.
	batches, err := svc.ProposeBulk(ctx, []string{"a1", "a2"}, "bash", "sync.sh", "bulk backup", "admin", "", 3600)
	if err != nil {
		t.Fatalf("ProposeBulk: %v", err)
	}
	if len(batches) != 1 || len(batches[0].JobIDs) != 2 {
		t.Fatalf("unexpected batches: %+v", batches)
	}
	for _, id := range batches[0].JobIDs {
		j, err := fs.GetJob(ctx, id)
		if err != nil || j.TimeoutSec != 3600 {
			t.Fatalf("bulk job %s TimeoutSec = %d (err=%v), want 3600", id, j.TimeoutSec, err)
		}
	}

	// 5. Out-of-range timeouts are rejected across entry points.
	for _, bad := range []int{-5, 4, 86401} {
		if _, err := svc.Propose(ctx, "a1", "bash", "echo", "bad", "admin", true, "", bad); err == nil {
			t.Errorf("Propose(timeout=%d) expected error", bad)
		}
		if _, err := svc.RunAutomatedWithTimeout(ctx, "a1", "bash", "echo", "bad", nil, bad, ""); err == nil {
			t.Errorf("RunAutomatedWithTimeout(timeout=%d) expected error", bad)
		}
		if _, err := svc.ProposeBulk(ctx, []string{"a1"}, "bash", "echo", "bad", "admin", "", bad); err == nil {
			t.Errorf("ProposeBulk(timeout=%d) expected error", bad)
		}
	}
}

// A sent job may still be running when its agent reconnects and the job is
// offered again. If its variables cannot be resolved this time, the run the
// agent already has stands: failing the job would drop its result when it
// arrives, perhaps hours later.
func TestRedispatchOfSentJobDoesNotFailIt(t *testing.T) {
	ctx := context.Background()
	st := newFakeStore()
	h := &recordingSender{}
	s := New(st, h)
	job := models.Job{AgentID: "a1", Type: models.JobRunScript, Shell: models.ShellBash, Script: "backup.sh", Variables: []string{"BACKUP_KEY"}, TimeoutSec: 7200}

	sent := job
	sent.ID, sent.Status = "j-sent", models.JobSent
	st.jobs[sent.ID] = &sent
	s.dispatch(ctx, &sent)
	if got := st.jobs["j-sent"].Status; got != models.JobSent {
		t.Fatalf("re-dispatched sent job status = %q, want it left %q", got, models.JobSent)
	}
	if len(h.sent["a1"]) != 0 {
		t.Fatalf("a job was re-sent without its variables: %d frames", len(h.sent["a1"]))
	}

	// One not yet delivered fails as before: nothing is running it.
	pending := job
	pending.ID, pending.Status = "j-pending", models.JobPending
	st.jobs[pending.ID] = &pending
	s.dispatch(ctx, &pending)
	if got := st.jobs["j-pending"].Status; got != models.JobFailed {
		t.Fatalf("undeliverable pending job status = %q, want %q", got, models.JobFailed)
	}
}

func TestStartAutonomousCapsTimeoutAt10Minutes(t *testing.T) {
	ctx := context.Background()
	scriptID := "sc-1"

	// Allowed: omitted (0 -> 600), shorter (120), and exact cap (600).
	for _, tc := range []struct {
		in   int
		want int
	}{
		{0, models.DefaultJobTimeoutSec},
		{120, 120},
		{models.MaxAutonomousJobTimeoutSec, models.MaxAutonomousJobTimeoutSec},
	} {
		st := &autonomousFakeStore{fakeStore: newFakeStore()}
		sender := &recordingSender{}
		svc := New(st, sender)
		j, err := svc.StartAutonomous(ctx, &models.Job{
			AgentID: "a1", Type: models.JobRunScript, Shell: models.ShellBash, Script: "echo ok",
			TimeoutSec: tc.in, Autonomy: models.AutonomyPreapproved, ScriptID: &scriptID,
		}, "pre-approved by admin (hash 0123456789ab)", "0123456789ab", store.AutonomyLimits{})
		if err != nil {
			t.Fatalf("StartAutonomous(timeout=%d) error = %v", tc.in, err)
		}
		if j.TimeoutSec != tc.want {
			t.Fatalf("StartAutonomous(timeout=%d) TimeoutSec = %d, want %d", tc.in, j.TimeoutSec, tc.want)
		}
		if got := decodeDispatchedJob(t, sender.sent["a1"]); got.TimeoutSec != tc.want {
			t.Fatalf("dispatched TimeoutSec = %d, want %d", got.TimeoutSec, tc.want)
		}
	}

	// Refused: anything above 600s must go through human approval, never autonomous dispatch.
	for _, over := range []int{models.MaxAutonomousJobTimeoutSec + 1, 7200, models.MaxJobTimeoutSec} {
		st := &autonomousFakeStore{fakeStore: newFakeStore()}
		sender := &recordingSender{}
		svc := New(st, sender)
		if _, err := svc.StartAutonomous(ctx, &models.Job{
			AgentID: "a1", Type: models.JobRunScript, Shell: models.ShellBash, Script: "echo long",
			TimeoutSec: over, Autonomy: models.AutonomyPreapproved, ScriptID: &scriptID,
		}, "pre-approved by admin (hash 0123456789ab)", "0123456789ab", store.AutonomyLimits{}); err == nil {
			t.Errorf("StartAutonomous(timeout=%d) unexpectedly succeeded", over)
		}
		if len(sender.sent["a1"]) != 0 {
			t.Errorf("StartAutonomous(timeout=%d) dispatched %d frames on refusal", over, len(sender.sent["a1"]))
		}
	}
}
