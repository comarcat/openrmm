package models

import (
	"encoding/json"
	"testing"

	"github.com/p1ngu/rmm/internal/protocol"
)

func TestExecutionModeHelpers(t *testing.T) {
	if _, err := NormalizeExecutionMode(""); err == nil {
		t.Fatalf("empty mode should be rejected by NormalizeExecutionMode")
	}
	if got, err := NormalizeExecutionMode("sandboxed"); err != nil || got != ExecSandboxed {
		t.Fatalf("sandboxed = (%q, %v)", got, err)
	}
	if got, err := NormalizeExecutionMode("elevated"); err != nil || got != ExecElevated {
		t.Fatalf("elevated = (%q, %v)", got, err)
	}
	if _, err := NormalizeExecutionMode("root"); err == nil {
		t.Fatalf("expected invalid mode to fail")
	}

	// StoredExecutionMode defaults omitted writes to sandboxed so an omission
	// can never silently grant full rights.
	if StoredExecutionMode("") != ExecSandboxed {
		t.Errorf("StoredExecutionMode(\"\") must be sandboxed")
	}
	if StoredExecutionMode(ExecElevated) != ExecElevated {
		t.Errorf("StoredExecutionMode(elevated) must be elevated")
	}

	// LeastPrivileged lowers whenever either side is sandboxed.
	if LeastPrivileged(ExecElevated, ExecElevated) != ExecElevated {
		t.Errorf("elevated+elevated must be elevated")
	}
	if LeastPrivileged(ExecElevated, ExecSandboxed) != ExecSandboxed {
		t.Errorf("elevated+sandboxed must be sandboxed")
	}
	if LeastPrivileged(ExecSandboxed, ExecElevated) != ExecSandboxed {
		t.Errorf("sandboxed+elevated must be sandboxed")
	}
	if LeastPrivileged(ExecSandboxed, "") != ExecSandboxed {
		t.Errorf("sandboxed+empty must be sandboxed")
	}

	// AgentReadsExecutionMode requires >= 0.15.0.
	if AgentReadsExecutionMode("0.14.2") || AgentReadsExecutionMode("") || AgentReadsExecutionMode("unknown") {
		t.Errorf("pre-0.15 or unknown version must return false")
	}
	if !AgentReadsExecutionMode("0.15.0") || !AgentReadsExecutionMode("0.16.1") {
		t.Errorf("0.15.0+ must return true")
	}
}

func TestOptionalExecutionModeJSON(t *testing.T) {
	var body struct {
		Mode OptionalExecutionMode `json:"execution_mode"`
	}
	if err := json.Unmarshal([]byte(`{}`), &body); err != nil {
		t.Fatalf("omitted: %v", err)
	}
	if body.Mode.Set || body.Mode.Resolve(ExecSandboxed) != ExecSandboxed {
		t.Fatalf("omitted resolved unexpectedly: %+v", body.Mode)
	}

	body = struct {
		Mode OptionalExecutionMode `json:"execution_mode"`
	}{}
	if err := json.Unmarshal([]byte(`{"execution_mode":"elevated"}`), &body); err != nil {
		t.Fatalf("elevated: %v", err)
	}
	if !body.Mode.Set || body.Mode.Resolve(ExecSandboxed) != ExecElevated {
		t.Fatalf("elevated resolved unexpectedly: %+v", body.Mode)
	}

	for _, bad := range []string{
		`{"execution_mode":null}`,
		`{"execution_mode":""}`,
		`{"execution_mode":"admin"}`,
		`{"execution_mode":123}`,
		`{"execution_mode":"sandboxed","EXECUTION_MODE":"elevated"}`,
	} {
		var dst struct {
			Mode OptionalExecutionMode `json:"execution_mode"`
		}
		if err := json.Unmarshal([]byte(bad), &dst); err == nil {
			t.Errorf("expected error for %s, got %+v", bad, dst.Mode)
		}
	}
}

func TestScriptSignatureCurrentAndPayload(t *testing.T) {
	sc := &Script{
		ID:            "s1",
		Shell:         ShellBash,
		Body:          "echo ok",
		ExecutionMode: ExecElevated,
		Params:        []ScriptParam{{Name: "svc", Kind: "enum", Values: []string{"nginx"}}},
		Variables:     []string{"MY_VAR"},
	}
	sc.Signature = protocol.ScriptSignatureVersion + " AAAA"
	sc.SignedHash = sc.ContentHashNow()

	if !sc.SignatureCurrent() {
		t.Fatalf("expected current signature")
	}
	payload, err := sc.SigningPayload()
	if err != nil {
		t.Fatalf("SigningPayload: %v", err)
	}
	if payload.Shell != ShellBash || payload.ExecutionMode != ExecElevated || len(payload.Params) != 1 || len(payload.Variables) != 1 {
		t.Fatalf("unexpected payload: %+v", payload)
	}

	// Changing execution_mode or body invalidates SignatureCurrent.
	scMode := *sc
	scMode.ExecutionMode = ExecSandboxed
	if scMode.SignatureCurrent() {
		t.Errorf("changing execution_mode must invalidate SignatureCurrent")
	}
	scBody := *sc
	scBody.Body = "echo tampered"
	if scBody.SignatureCurrent() {
		t.Errorf("changing body must invalidate SignatureCurrent")
	}
}

func TestValidateCheckSandboxOptions(t *testing.T) {
	// Legitimate control: sandboxed script check with network:none and constrained_language.
	ok := &Check{
		Name:          "Sandboxed PS check",
		Type:          CheckScript,
		ExecutionMode: ExecSandboxed,
		IntervalSec:   60,
		TimeoutSec:    30,
		FailureCount:  2,
		RecoveryCount: 2,
		Config:        json.RawMessage(`{"shell":"powershell","script":"Write-Output ok","network":"none","constrained_language":true}`),
	}
	if err := ValidateCheck(ok); err != nil {
		t.Fatalf("valid sandboxed script check failed: %v", err)
	}

	// Security regression: sandbox isolation options must be rejected when execution_mode is elevated.
	elevNet := &Check{
		Name:          "Elevated net check",
		Type:          CheckScript,
		ExecutionMode: ExecElevated,
		IntervalSec:   60,
		TimeoutSec:    30,
		FailureCount:  2,
		RecoveryCount: 2,
		Config:        json.RawMessage(`{"shell":"bash","script":"echo ok","network":"none"}`),
	}
	if err := ValidateCheck(elevNet); err == nil {
		t.Errorf("expected error for network:none on elevated check")
	}
	elevCLM := &Check{
		Name:          "Elevated CLM check",
		Type:          CheckScript,
		ExecutionMode: ExecElevated,
		IntervalSec:   60,
		TimeoutSec:    30,
		FailureCount:  2,
		RecoveryCount: 2,
		Config:        json.RawMessage(`{"shell":"powershell","script":"Write-Output ok","constrained_language":true}`),
	}
	if err := ValidateCheck(elevCLM); err == nil {
		t.Errorf("expected error for constrained_language on elevated check")
	}

	// Invalid network value rejected.
	badNet := &Check{
		Name:          "Bad net check",
		Type:          CheckScript,
		ExecutionMode: ExecSandboxed,
		IntervalSec:   60,
		TimeoutSec:    30,
		FailureCount:  2,
		RecoveryCount: 2,
		Config:        json.RawMessage(`{"shell":"bash","script":"echo ok","network":"host"}`),
	}
	if err := ValidateCheck(badNet); err == nil {
		t.Errorf("expected error for invalid network option")
	}
}

// A sandboxed script that has not been sent, on an agent that predates the mode,
// is held with a message to update the agent. Every other combination is not:
// an elevated script has always run the same way, a sent or finished job has
// nothing left to hold, and an agent that enforces the mode needs no update.
func TestHeldForAgentUpdate(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		typ, mode, status, agentVersion string
		want                            bool
	}{
		{"sandboxed pending on 0.14.2", JobRunScript, ExecSandboxed, JobPending, "0.14.2", true},
		{"sandboxed awaiting approval on 0.14.2", JobRunScript, ExecSandboxed, JobAwaitingApproval, "0.14.2", true},
		{"no mode means sandboxed", JobRunScript, "", JobPending, "0.14.2", true},
		{"agent reporting no version", JobRunScript, ExecSandboxed, JobPending, "", true},
		{"agent that enforces the mode", JobRunScript, ExecSandboxed, JobPending, "0.15.0", false},
		{"a later agent", JobRunScript, ExecSandboxed, JobPending, "1.2.0", false},
		{"elevated is never held", JobRunScript, ExecElevated, JobPending, "0.14.2", false},
		{"already sent", JobRunScript, ExecSandboxed, JobSent, "0.14.2", false},
		{"already finished", JobRunScript, ExecSandboxed, JobCompleted, "0.14.2", false},
		{"already failed", JobRunScript, ExecSandboxed, JobFailed, "0.14.2", false},
		{"device queries are not scripts", JobDeviceQuery, ExecSandboxed, JobPending, "0.14.2", false},
	} {
		if got := HeldForAgentUpdate(tc.typ, tc.mode, tc.status, tc.agentVersion); got != tc.want {
			t.Errorf("%s: HeldForAgentUpdate = %v, want %v", tc.name, got, tc.want)
		}
	}
}
