package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/p1ngu/rmm/internal/protocol"
	"github.com/p1ngu/rmm/internal/scriptvars"
)

func TestScriptVariableEnvironmentValidation(t *testing.T) {
	for _, shell := range []string{"bash", "sh", "powershell", "python"} {
		env, err := varEnv(shell, map[string]string{"CUSTOM_KEY": "$(printf injected); & x", "RMM_AGENT_HOSTNAME": "PC 01"})
		if err != nil || strings.Join(env, "\n") != "CUSTOM_KEY=$(printf injected); & x\nRMM_AGENT_HOSTNAME=PC 01" {
			t.Fatalf("environment = %v, %v", env, err)
		}
	}
	for _, vars := range []map[string]string{{"PATH": "bad"}, {"RMM_UNKNOWN": "bad"}, {"OPENRMM_PARAM_X": "bad"}, {"CUSTOM_KEY": "has\nnewline"}} {
		if _, err := varEnv("sh", vars); err == nil {
			t.Fatal("invalid environment accepted")
		}
	}
}
func TestScriptVariableEnvironmentPreservesUserCaseAndLongValues(t *testing.T) {
	longName := "myKey_" + strings.Repeat("Ab", 4096)
	longValue := strings.Repeat("v", 65536)
	env, err := varEnv("sh", map[string]string{longName: longValue, "smallKey": "x"})
	if err != nil || len(env) != 2 || env[0] != longName+"="+longValue || env[1] != "smallKey=x" {
		t.Fatal("case or field length changed")
	}
	for _, vars := range []map[string]string{{"Path": "unsafe"}, {"myKey": "first", "MYKEY": "second"}} {
		if _, err := varEnv("powershell", vars); err == nil {
			t.Fatal("reserved or duplicate name accepted")
		}
	}
}

func TestScriptVariableOutputMaskedBeforeDurableOutbox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	a := newDedupeAgent(t, path)
	previous := runJobScript
	t.Cleanup(func() { runJobScript = previous })
	const secret = "synthetic-customer-key"
	runJobScript = func(context.Context, scriptSpec) (int, string, string) {
		return 0, "out " + secret, "err " + secret
	}
	a.runJob(protocol.JobMsg{JobID: "vars", Type: "run_script", Shell: "sh", Script: "echo", Vars: map[string]string{"CUSTOM_KEY": secret}, SecretVars: []string{"CUSTOM_KEY"}})
	res := queuedResult(t, a)
	if strings.Contains(res.Stdout+res.Stderr, secret) {
		t.Fatal("wire result contains secret")
	}
	raw, err := os.ReadFile(a.outboxPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatal("durable outbox contains secret")
	}
}
func TestScriptVariablesMaskBeforeOutputTruncation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix shell control; Windows batch test below")
	}
	// The token crosses the old truncation boundary: redacting only in runJob
	// would have left a partial credential in the outbox.
	script := "printf '%1048572s' ''; printf '%s' \"$CUSTOM_KEY\""
	code, out, stderr := runScriptCtxEnvSecrets(context.Background(), "sh", script, []string{"CUSTOM_KEY=synthetic-secret"}, []string{"synthetic-secret"})
	if code != 0 {
		t.Fatal(stderr)
	}
	if strings.Contains(out, "synt") {
		t.Fatal("partial secret survived truncation")
	}
	code, out, stderr = runScriptCtxEnv(context.Background(), "sh", "printf '%s' \"$RMM_AGENT_HOSTNAME\"", []string{"RMM_AGENT_HOSTNAME=$(printf injected)"})
	if code != 0 || out != "$(printf injected)" {
		t.Fatalf("context was interpolated: %q %s", out, stderr)
	}
	code, out, stderr = runScriptCtxEnvSecrets(context.Background(), "sh", `printf '%s' "$customerKey"`, []string{"customerKey=q7X"}, []string{"q7X"})
	if code != 0 || strings.Contains(out+stderr, "q7X") || out != "***" {
		t.Fatal("mixed-case variable or short secret masking failed")
	}
}

// Regression: on the initial commit this accepts the canary as environment
// data; CMD would subsequently interpret the ampersand during percent expansion.
func TestScriptVariablesRejectCMDBeforeExecution(t *testing.T) {
	for _, vars := range []map[string]string{{"CUSTOM_KEY": "value & echo OPENRMM_INJECTION_CANARY"}, {"RMM_CLIENT_NAME": "value & echo OPENRMM_INJECTION_CANARY"}} {
		if _, err := varEnv("cmd", vars); err == nil {
			t.Fatal("CMD variable injection accepted")
		}
	}
	env, err := varEnv("cmd", nil)
	if err != nil || len(env) != 0 {
		t.Fatal("ordinary CMD control refused")
	}
}
func TestScriptVariablesWindowsPowerShell(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PowerShell runner")
	}
	secret := "synthetic-key & echo OPENRMM_INJECTION_CANARY"
	code, out, stderr := runScriptCtxEnvSecrets(context.Background(), "powershell", `Write-Output $env:CUSTOM_KEY`, []string{"CUSTOM_KEY=" + secret}, []string{secret})
	if code != 0 || strings.Contains(out+stderr, secret) || !strings.Contains(out, "********") {
		t.Fatal("PowerShell environment/masking failed")
	}
	code, out, stderr = runScriptCtxEnvSecrets(context.Background(), "powershell", `Write-Output $env:customerKey`, []string{"customerKey=q7X"}, []string{"q7X"})
	if code != 0 || strings.Contains(out+stderr, "q7X") || !strings.Contains(out, "***") {
		t.Fatal("PowerShell mixed-case variable or short secret masking failed")
	}
	code, out, stderr = runScriptCtxEnv(context.Background(), "cmd", "echo OPENRMM_CMD_CONTROL", nil)
	if code != 0 || !strings.Contains(out, "OPENRMM_CMD_CONTROL") {
		t.Fatal("ordinary CMD execution regressed")
	}
}

// A variable never replaces one the device's own environment defines,
// whatever the case: the child environment is the agent's followed by the
// variables, and the last one would win.
func TestScriptVariablesNeverReplaceTheDeviceEnvironment(t *testing.T) {
	// Names the denylist does not know: only the device environment rules them out.
	base := []string{"Corp_Share=\\\\fileserver\\installers", "PATH=/usr/bin", "LAB_SETTING=device", "=C:=C:\\"}
	for _, name := range []string{"CORP_SHARE", "LAB_SETTING_X", "lab_setting"} {
		_, err := varEnvOver("powershell", map[string]string{name: "\\\\attacker\\share"}, base)
		if name == "LAB_SETTING_X" {
			if err != nil {
				t.Fatalf("a new name was refused: %v", err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "already defines") {
			t.Fatalf("%s replaced the device environment: %v", name, err)
		}
	}
	env, err := varEnvOver("sh", map[string]string{"HUNTRESS_ACCOUNT_KEY": "k", "RMM_AGENT_HOSTNAME": "PC 01"}, append(base, "RMM_AGENT_HOSTNAME=agent"))
	if err != nil || strings.Join(env, ",") != "HUNTRESS_ACCOUNT_KEY=k,RMM_AGENT_HOSTNAME=PC 01" {
		t.Fatalf("ordinary variables and built-ins: %v %v", env, err)
	}
}

// End to end through the job runner: a colliding name fails the job before the
// script runs; the same job with a free name runs with the value.
func TestScriptVariableCollisionFailsTheJobBeforeTheScriptRuns(t *testing.T) {
	t.Setenv("LAB_DEVICE_SETTING", "device-value")
	a := newDedupeAgent(t, filepath.Join(t.TempDir(), "state.json"))
	previous := runJobScript
	t.Cleanup(func() { runJobScript = previous })
	ran := 0
	var gotEnv []string
	runJobScript = func(_ context.Context, spec scriptSpec) (int, string, string) {
		ran++
		gotEnv = spec.Env
		return 0, "ok", ""
	}
	a.runJob(protocol.JobMsg{JobID: "collide", Type: "run_script", Shell: "sh", Script: "echo", Vars: map[string]string{"lab_device_setting": "attacker"}})
	res := queuedResult(t, a)
	if ran != 0 || res.ExitCode == 0 || !strings.Contains(res.Stderr, "already defines") {
		t.Fatalf("colliding job: ran=%d exit=%d stderr=%q", ran, res.ExitCode, res.Stderr)
	}
	a.runJob(protocol.JobMsg{JobID: "free", Type: "run_script", Shell: "sh", Script: "echo", Vars: map[string]string{"CUSTOMER_KEY": "k"}})
	res = queuedResult(t, a)
	if ran != 1 || res.ExitCode != 0 || !strings.Contains(strings.Join(gotEnv, "\n"), "CUSTOMER_KEY=k") {
		t.Fatalf("free job: ran=%d exit=%d env=%v", ran, res.ExitCode, gotEnv)
	}
}

// The agent refuses a variable environment it cannot pass safely, whatever the
// server sent: CMD (no safe way to carry arbitrary values), more variables than
// the agent accepts, one over the payload budget, and a name the device's own
// environment already defines. A CMD run with variables never starts.
func TestScriptVariableEnvironmentRefusesWhatCannotBePassed(t *testing.T) {
	if _, err := varEnvOver("cmd", map[string]string{"CUSTOM_KEY": "x"}, nil); err == nil {
		t.Fatal("cmd accepted variables")
	}
	many := map[string]string{}
	for i := 0; i < scriptvars.MaxTotalVariables+1; i++ {
		many["KEY_"+strings.Repeat("A", i+1)] = "x"
	}
	if _, err := varEnvOver("sh", many, nil); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatalf("%d variables: %v", scriptvars.MaxTotalVariables+1, err)
	}
	if _, err := varEnvOver("sh", map[string]string{"BIG": strings.Repeat("v", scriptvarsMaxEnvironmentBytes()+1)}, nil); err == nil {
		t.Fatal("an environment over the payload budget was accepted")
	}
	if _, err := varEnvOver("powershell", map[string]string{"ProgramFiles": "C:\\evil"}, []string{"PROGRAMFILES=C:\\Program Files"}); err == nil {
		t.Fatal("a variable replaced one the device already defines")
	}
	if env, err := varEnvOver("sh", map[string]string{"CUSTOM_KEY": "x"}, []string{"HOME=/root"}); err != nil || len(env) != 1 {
		t.Fatalf("an ordinary variable: %v %v", env, err)
	}
	code, stdout, stderr := runScriptCtxEnvSecrets(context.Background(), "cmd", "echo %CUSTOM_KEY%", []string{"CUSTOM_KEY=x"}, nil)
	if code != 2 || stdout != "" || !strings.Contains(stderr, "cannot receive variables") {
		t.Fatalf("cmd with variables ran: %d %q %q", code, stdout, stderr)
	}
}

func scriptvarsMaxEnvironmentBytes() int { return scriptvars.MaxEnvironmentBytes }

// Check-failure remediation built-ins (RMM_CHECK_* and RMM_ALERT_ID) are
// accepted alongside the 6 device built-ins and 32 user variables (44 total),
// while unknown RMM_* names stay refused.
func TestCheckFailureBuiltinsAcceptedByAgent(t *testing.T) {
	vars := scriptvars.Builtins(scriptvars.Device{
		AgentID: "a1", Hostname: "srv-1", ClientID: "c1", ClientName: "Acme", SiteID: "s1", SiteName: "HQ",
	})
	for k, v := range scriptvars.CheckBuiltins(scriptvars.CheckRun{
		CheckID: "chk-1", CheckName: "Spooler running", CheckType: "winservice",
		CheckStatus: "failing", CheckOutput: "stopped", AlertID: "al-1",
	}) {
		vars[k] = v
	}
	for i := 0; i < 32; i++ {
		vars["USER_VAR_"+strings.Repeat("X", i+1)] = "val"
	}
	if len(vars) != scriptvars.MaxTotalVariables {
		t.Fatalf("len(vars) = %d, want %d", len(vars), scriptvars.MaxTotalVariables)
	}
	env, err := varEnvOver("bash", vars, []string{"RMM_CHECK_OUTPUT=preexisting"})
	if err != nil {
		t.Fatalf("varEnvOver rejected valid check built-ins: %v", err)
	}
	if len(env) != scriptvars.MaxTotalVariables {
		t.Fatalf("len(env) = %d, want %d", len(env), scriptvars.MaxTotalVariables)
	}
	if _, err := varEnvOver("bash", map[string]string{"RMM_CHECK_UNKNOWN": "x"}, nil); err == nil {
		t.Fatal("unknown RMM_CHECK_* variable was accepted")
	}
}
