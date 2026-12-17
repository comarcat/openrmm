package jobs

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
)

type captureHub struct {
	online map[string]bool
	sent   map[string][][]byte
}

func newCaptureHub(onlineAgents ...string) *captureHub {
	m := map[string]bool{}
	for _, id := range onlineAgents {
		m[id] = true
	}
	return &captureHub{online: m, sent: map[string][][]byte{}}
}

func (h *captureHub) Send(agentID string, msg []byte) bool {
	if !h.online[agentID] {
		return false
	}
	cp := append([]byte(nil), msg...)
	h.sent[agentID] = append(h.sent[agentID], cp)
	return true
}

func (h *captureHub) frames(agentID string) [][]byte { return h.sent[agentID] }

// A sandboxed script is never sent to an agent that predates execution_mode:
// it would ignore the field and run the script with full rights. Nothing fails
// and nothing is refused (RFC #349): every entrypoint creates the job, the job
// stays unsent, and it goes out once the device reports a version that enforces
// the mode.
func TestSandboxedIsHeldNotFailedOnPre015Agents(t *testing.T) {
	ctx := context.Background()
	st := newFakeStore()
	st.agents["old"] = true
	st.agents["new"] = true
	st.versions["old"] = "0.14.2"
	st.versions["new"] = "0.15.0"
	hub := newCaptureHub("old", "new")
	svc := New(st, hub)

	sandboxScript := &models.Script{ID: "sc-sb", Name: "Diag", Shell: "bash", Body: "uptime", ExecutionMode: models.ExecSandboxed}
	elevScript := &models.Script{ID: "sc-el", Name: "Restart", Shell: "bash", Body: "systemctl restart nginx", ExecutionMode: models.ExecElevated}

	var held []string
	hold := func(name string, j *models.Job, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s on 0.14.2 must be held, not refused: %v", name, err)
			return
		}
		if j.Status != models.JobPending {
			t.Errorf("%s on 0.14.2: status %q, want pending (held)", name, j.Status)
		}
		held = append(held, j.ID)
	}
	j, err := svc.Propose(ctx, "old", "bash", "uptime", "diag", "admin", false, models.ExecSandboxed)
	hold("Propose sandboxed", j, err)
	j, err = svc.Propose(ctx, "old", "bash", "uptime", "diag", "admin", false, "")
	hold("Propose with no mode (sandboxed)", j, err)
	j, err = svc.RunScriptWithParams(ctx, "old", sandboxScript, nil, "diag", "admin", false)
	hold("RunScriptWithParams sandboxed", j, err)
	j, err = svc.RunAutomated(ctx, "old", "bash", "uptime", "task", nil, models.ExecSandboxed)
	hold("RunAutomated sandboxed", j, err)
	// An elevated task running a sandboxed library script runs the less
	// privileged of the two, sandboxed, so it is held too.
	j, err = svc.RunAutomated(ctx, "old", sandboxScript.Shell, sandboxScript.Body, "task", nil, models.ExecElevated, sandboxScript)
	hold("RunAutomated elevated task + sandboxed script", j, err)
	// Approval-gated entrypoints create awaiting jobs; the hold applies when
	// they are approved and dispatched.
	if _, _, err := svc.ProposeBatch(ctx, []string{"new", "old"}, "bash", "uptime", "batch", "admin", models.ExecSandboxed); err != nil {
		t.Errorf("ProposeBatch with a 0.14.2 member must not be refused: %v", err)
	}
	if _, err := svc.ProposeBulk(ctx, []string{"new", "old"}, "bash", "uptime", "bulk", "admin", models.ExecSandboxed); err != nil {
		t.Errorf("ProposeBulk with a 0.14.2 member must not be refused: %v", err)
	}
	if _, err := svc.ProposeBulkScript(ctx, []string{"new", "old"}, sandboxScript, nil, "bulk lib", "admin"); err != nil {
		t.Errorf("ProposeBulkScript with a 0.14.2 member must not be refused: %v", err)
	}
	if len(hub.frames("old")) != 0 {
		t.Fatalf("%d frames were sent to the outdated agent before any update", len(hub.frames("old")))
	}
	for _, id := range held {
		if got, _ := st.GetJob(ctx, id); got.Status != models.JobPending {
			t.Fatalf("held job %s is %q, want pending (never failed)", id, got.Status)
		}
	}

	// A reconnect of the same outdated agent still sends nothing and fails nothing.
	svc.DispatchPending(ctx, "old")
	if len(hub.frames("old")) != 0 {
		t.Fatalf("DispatchPending sent %d frames to the outdated agent", len(hub.frames("old")))
	}
	for _, id := range held {
		if got, _ := st.GetJob(ctx, id); got.Status != models.JobPending {
			t.Fatalf("held job %s became %q after a reconnect", id, got.Status)
		}
	}

	// Legitimate controls. Elevated runs on 0.14.2 exactly as before, sandboxed
	// runs on 0.15.0 immediately, and the held jobs go out once the agent is updated.
	if j, err := svc.Propose(ctx, "old", "bash", "echo root", "elev", "admin", false, models.ExecElevated); err != nil || j.Status != models.JobSent {
		t.Fatalf("elevated control on 0.14.2: status=%v err=%v, want sent", statusOf(j), err)
	}
	if j, err := svc.RunScriptWithParams(ctx, "old", elevScript, nil, "elev lib", "admin", false); err != nil || j.Status != models.JobSent {
		t.Fatalf("elevated library control on 0.14.2: status=%v err=%v, want sent", statusOf(j), err)
	}
	if j, err := svc.Propose(ctx, "new", "bash", "uptime", "sb", "admin", false, models.ExecSandboxed); err != nil || j.Status != models.JobSent {
		t.Fatalf("sandboxed control on 0.15.0: status=%v err=%v, want sent", statusOf(j), err)
	}
	st.versions["old"] = "0.15.0"
	before := len(hub.frames("old"))
	svc.DispatchPending(ctx, "old")
	if got := len(hub.frames("old")) - before; got < len(held) {
		t.Fatalf("after the update %d frames were sent, want at least the %d held jobs", got, len(held))
	}
	for _, id := range held {
		if got, _ := st.GetJob(ctx, id); got.Status != models.JobSent {
			t.Fatalf("held job %s is %q after the update, want sent", id, got.Status)
		}
	}
}

func statusOf(j *models.Job) string {
	if j == nil {
		return "<nil>"
	}
	return j.Status
}

// A device that is downgraded, or a job approved after the device fell behind,
// is held the same way: approval is not refused, the job just is not sent until
// the agent enforces the mode.
func TestSandboxedHoldAppliesOnApproveAndDispatch(t *testing.T) {
	ctx := context.Background()
	st := newFakeStore()
	st.versions["a1"] = "0.15.0"
	hub := newCaptureHub("a1")
	svc := New(st, hub)

	// 1. Proposed while the agent is 0.15.0, approved after it fell back to 0.14.2.
	j, err := svc.Propose(ctx, "a1", "bash", "uptime", "diag", "admin", true, models.ExecSandboxed)
	if err != nil {
		t.Fatal(err)
	}
	st.versions["a1"] = "0.14.2"
	approved, err := svc.Approve(ctx, j.ID, "approver")
	if err != nil {
		t.Fatalf("approving a job whose agent is outdated must not fail: %v", err)
	}
	if approved.Status != models.JobPending {
		t.Fatalf("approved job is %q, want pending (approved, held)", approved.Status)
	}
	if len(hub.frames("a1")) != 0 {
		t.Fatalf("a frame was sent to the outdated agent on approval")
	}

	// Control: once the agent is updated, the approved job is sent.
	st.versions["a1"] = "0.15.0"
	svc.DispatchPending(ctx, "a1")
	if len(hub.frames("a1")) != 1 {
		t.Fatalf("expected 1 frame after the update, got %d", len(hub.frames("a1")))
	}
	if got, _ := st.GetJob(ctx, j.ID); got.Status != models.JobSent {
		t.Fatalf("job is %q after the update, want sent", got.Status)
	}

	// 2. A pending job created while the agent was offline on 0.15.0, whose agent
	// reconnects as 0.14.2: it must neither be sent nor failed.
	hubOffline := newCaptureHub()
	svc2 := New(st, hubOffline)
	j2, err := svc2.Propose(ctx, "a1", "bash", "uptime", "offline diag", "admin", false, models.ExecSandboxed)
	if err != nil {
		t.Fatal(err)
	}
	if j2.Status != models.JobPending {
		t.Fatalf("offline job status=%q want pending", j2.Status)
	}
	st.versions["a1"] = "0.14.2"
	svc.DispatchPending(ctx, "a1")
	if len(hub.frames("a1")) != 1 {
		t.Fatalf("DispatchPending sent a sandboxed job to a downgraded agent")
	}
	if got, _ := st.GetJob(ctx, j2.ID); got.Status != models.JobPending || got.Stderr != "" {
		t.Fatalf("held job = (%q, %q), want pending with no failure output", got.Status, got.Stderr)
	}
}

// Autonomous runs happen now or never, so they cannot wait for an update: a
// sandboxed one for an outdated agent is the one place the service still says no,
// with the message to update the agent.
func TestAutonomousSandboxedRefusesOutdatedAgent(t *testing.T) {
	old := &models.Agent{ID: "a1", Hostname: "host-a1", Version: "0.14.2"}
	err := agentCanRunAutonomously(old, models.ExecSandboxed)
	if err == nil || !strings.Contains(err.Error(), models.MinAgentVersionExecutionMode) || !strings.Contains(err.Error(), "update the agent") {
		t.Fatalf("outdated agent: %v, want a message to update the agent", err)
	}
	if err := agentCanRunAutonomously(old, ""); err == nil {
		t.Fatal("no mode means sandboxed and must be refused on an outdated agent")
	}
	if err := agentCanRunAutonomously(old, models.ExecElevated); err != nil {
		t.Fatalf("elevated has always run the same way: %v", err)
	}
	if err := agentCanRunAutonomously(&models.Agent{Version: "0.15.0"}, models.ExecSandboxed); err != nil {
		t.Fatalf("an agent that enforces the mode: %v", err)
	}
	if err := agentCanRunAutonomously(&models.Agent{Version: ""}, models.ExecSandboxed); err == nil {
		t.Fatal("an agent reporting no version is not assumed capable")
	}
}

func TestSignedLibraryScriptSnapshotAndWirePropagation(t *testing.T) {
	ctx := context.Background()
	st := newFakeStore()
	st.versions["a1"] = "0.15.0"
	hub := newCaptureHub("a1")
	svc := New(st, hub)

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sc := &models.Script{
		ID:            "signed-script-1",
		Name:          "Restart web",
		Shell:         "bash",
		Body:          "systemctl restart \"$OPENRMM_PARAM_UNIT\"",
		ExecutionMode: models.ExecElevated,
		Params:        []models.ScriptParam{{Name: "unit", Kind: "enum", Values: []string{"nginx", "caddy"}}},
	}
	payload, err := sc.SigningPayload()
	if err != nil {
		t.Fatal(err)
	}
	sig, err := protocol.SignScriptPayload(payload, priv)
	if err != nil {
		t.Fatal(err)
	}
	sc.Signature = sig
	sc.SignedHash = sc.ContentHashNow()

	// Control: RunScriptWithParams snapshots signature + param defs onto Job and JobMsg.
	j, err := svc.RunScriptWithParams(ctx, "a1", sc, map[string]string{"unit": "nginx"}, "library: Restart web", "admin", false)
	if err != nil {
		t.Fatalf("RunScriptWithParams: %v", err)
	}
	if j.ScriptSignature != sig || len(j.ScriptParamDefs) != 1 || j.ScriptParamDefs[0].Name != "unit" {
		t.Fatalf("job missing signature snapshot: %+v", j)
	}
	frames := hub.frames("a1")
	if len(frames) != 1 {
		t.Fatalf("expected 1 wire frame, got %d", len(frames))
	}
	var env protocol.Envelope
	if err := json.Unmarshal(frames[0], &env); err != nil {
		t.Fatal(err)
	}
	var msg protocol.JobMsg
	if err := json.Unmarshal(env.Data, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.ScriptID != sc.ID || msg.ScriptSignature != sig || len(msg.ScriptParamDefs) != 1 {
		t.Fatalf("JobMsg missing signed metadata: %+v", msg)
	}

	// Security regression 1: stale signature (content changed after signing) must NOT attach.
	stale := *sc
	stale.Body = "echo tampered"
	jStale, err := svc.RunScriptWithParams(ctx, "a1", &stale, map[string]string{"unit": "nginx"}, "stale", "admin", false)
	if err != nil {
		t.Fatal(err)
	}
	if jStale.ScriptSignature != "" {
		t.Errorf("stale signature attached to job: %q", jStale.ScriptSignature)
	}

	// Security regression 2: sandboxed task running an elevated signed library script
	// lowers execution_mode via LeastPrivileged and must NOT attach the mismatched elevated signature.
	noParamSigned := &models.Script{
		ID:            "signed-script-2",
		Name:          "Maintenance",
		Shell:         "bash",
		Body:          "echo maint",
		ExecutionMode: models.ExecElevated,
	}
	p2, err := noParamSigned.SigningPayload()
	if err != nil {
		t.Fatal(err)
	}
	sig2, err := protocol.SignScriptPayload(p2, priv)
	if err != nil {
		t.Fatal(err)
	}
	noParamSigned.Signature = sig2
	noParamSigned.SignedHash = noParamSigned.ContentHashNow()

	jLowered, err := svc.RunAutomated(ctx, "a1", noParamSigned.Shell, noParamSigned.Body, "task", nil, models.ExecSandboxed, noParamSigned)
	if err != nil {
		t.Fatal(err)
	}
	if jLowered.ExecutionMode != models.ExecSandboxed {
		t.Fatalf("expected lowered sandboxed mode, got %q", jLowered.ExecutionMode)
	}
	if jLowered.ScriptSignature != "" {
		t.Errorf("elevated signature attached to lowered sandboxed task job: %q", jLowered.ScriptSignature)
	}

	// Control: elevated task running the same elevated signed library script DOES carry the signature.
	jMatched, err := svc.RunAutomated(ctx, "a1", noParamSigned.Shell, noParamSigned.Body, "task", nil, models.ExecElevated, noParamSigned)
	if err != nil {
		t.Fatal(err)
	}
	if jMatched.ScriptSignature != sig2 {
		t.Errorf("elevated task + elevated signed script missed signature: got %q", jMatched.ScriptSignature)
	}
}
