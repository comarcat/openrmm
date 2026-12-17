package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/p1ngu/rmm/internal/protocol"
)

func genAgentSigningKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	return pub, priv, base64.StdEncoding.EncodeToString(pub)
}

func signedTestJob(t *testing.T, priv ed25519.PrivateKey, mode string) protocol.JobMsg {
	t.Helper()
	payload := protocol.ScriptSignaturePayload{
		Version:       protocol.ScriptSignatureVersion,
		Shell:         "sh",
		ExecutionMode: mode,
		Body:          "echo ok",
		Params:        []protocol.ScriptParamDef{{Name: "target", Kind: "enum", Values: []string{"web", "db"}}},
		Variables:     []string{"DEPLOY_TAG"},
	}
	sig, err := protocol.SignScriptPayload(payload, priv)
	if err != nil {
		t.Fatalf("SignScriptPayload: %v", err)
	}
	return protocol.JobMsg{
		JobID:           "job-1",
		Type:            "run_script",
		Shell:           payload.Shell,
		Script:          payload.Body,
		ExecutionMode:   mode,
		ScriptID:        "script-1",
		ScriptSignature: sig,
		ScriptParamDefs: payload.Params,
		ScriptVarNames:  payload.Variables,
		Params:          map[string]string{"target": "web"},
		Vars:            map[string]string{"DEPLOY_TAG": "v1", "RMM_AGENT_ID": "a1"},
	}
}

func TestLocalPolicyMatrix(t *testing.T) {
	pub, priv, _ := genAgentSigningKey(t)
	_, otherPriv, _ := genAgentSigningKey(t)

	signedElev := signedTestJob(t, priv, protocol.ExecElevated)
	signedSandbox := signedTestJob(t, priv, protocol.ExecSandboxed)
	unsignedElev := protocol.JobMsg{JobID: "j2", Type: "run_script", Shell: "sh", Script: "echo root", ExecutionMode: protocol.ExecElevated}
	unsignedSandbox := protocol.JobMsg{JobID: "j3", Type: "run_script", Shell: "sh", Script: "echo ok", ExecutionMode: protocol.ExecSandboxed}

	// 1. PolicyFull (default): allows everything including terminal.
	full := localPolicy{ExecutionPolicy: PolicyFull, AllowAdhocScripts: true}
	if _, _, err := full.evaluateScriptJob(unsignedElev, protocol.ExecElevated); err != nil {
		t.Errorf("full refused elevated job: %v", err)
	}
	if _, _, err := full.evaluateScriptCheck(protocol.ExecElevated, "", false); err != nil {
		t.Errorf("full refused elevated check: %v", err)
	}
	if err := full.allowTerminal(); err != nil {
		t.Errorf("full refused terminal: %v", err)
	}

	// 2. PolicyReadOnly: refuses ALL script jobs, script checks, and terminal.
	ro := localPolicy{ExecutionPolicy: PolicyReadOnly, AllowAdhocScripts: true, ScriptSigningKeys: []ed25519.PublicKey{pub}}
	for _, job := range []protocol.JobMsg{unsignedSandbox, signedSandbox, unsignedElev, signedElev} {
		mode := job.ExecutionMode
		if _, _, err := ro.evaluateScriptJob(job, mode); err == nil {
			t.Errorf("read_only allowed job %s (%s)", job.JobID, mode)
		}
	}
	if _, _, err := ro.evaluateScriptCheck(protocol.ExecSandboxed, "", false); err == nil {
		t.Errorf("read_only allowed sandboxed script check")
	}
	if err := ro.allowTerminal(); err == nil {
		t.Errorf("read_only allowed terminal")
	}

	// 3. PolicySandboxOnly: allows sandboxed, refuses elevated (even validly signed!) and terminal.
	sbo := localPolicy{ExecutionPolicy: PolicySandboxOnly, AllowAdhocScripts: true, ScriptSigningKeys: []ed25519.PublicKey{pub}}
	if _, _, err := sbo.evaluateScriptJob(unsignedSandbox, protocol.ExecSandboxed); err != nil {
		t.Errorf("sandbox_only refused sandboxed job: %v", err)
	}
	if _, _, err := sbo.evaluateScriptCheck(protocol.ExecSandboxed, "", false); err != nil {
		t.Errorf("sandbox_only refused sandboxed check: %v", err)
	}
	if _, _, err := sbo.evaluateScriptJob(unsignedElev, protocol.ExecElevated); err == nil {
		t.Errorf("sandbox_only allowed unsigned elevated job")
	}
	if _, _, err := sbo.evaluateScriptJob(signedElev, protocol.ExecElevated); err == nil {
		t.Errorf("sandbox_only allowed signed elevated job")
	}
	if _, _, err := sbo.evaluateScriptCheck(protocol.ExecElevated, "", false); err == nil {
		t.Errorf("sandbox_only allowed elevated check")
	}
	if err := sbo.allowTerminal(); err == nil {
		t.Errorf("sandbox_only allowed terminal")
	}

	// 4. PolicySignedElevatedOnly: allows sandboxed & validly signed elevated; refuses unsigned/tampered elevated & terminal.
	seo := localPolicy{ExecutionPolicy: PolicySignedElevatedOnly, AllowAdhocScripts: true, ScriptSigningKeys: []ed25519.PublicKey{pub}}
	if _, _, err := seo.evaluateScriptJob(unsignedSandbox, protocol.ExecSandboxed); err != nil {
		t.Errorf("signed_elevated_only refused sandboxed job: %v", err)
	}
	if _, _, err := seo.evaluateScriptJob(signedElev, protocol.ExecElevated); err != nil {
		t.Errorf("signed_elevated_only refused validly signed elevated job: %v", err)
	}
	if _, _, err := seo.evaluateScriptJob(unsignedElev, protocol.ExecElevated); err == nil {
		t.Errorf("signed_elevated_only allowed unsigned elevated job")
	}
	if _, _, err := seo.evaluateScriptCheck(protocol.ExecElevated, "", false); err == nil {
		t.Errorf("signed_elevated_only allowed elevated script check")
	}
	if err := seo.allowTerminal(); err == nil {
		t.Errorf("signed_elevated_only allowed terminal")
	}

	// Tampering body, mode, params, vars, or signing with wrong key MUST fail.
	tamperedBody := signedElev
	tamperedBody.Script = "echo evil"
	if _, _, err := seo.evaluateScriptJob(tamperedBody, protocol.ExecElevated); err == nil {
		t.Errorf("tampered body allowed under signed_elevated_only")
	}
	wrongKeyJob := signedTestJob(t, otherPriv, protocol.ExecElevated)
	if _, _, err := seo.evaluateScriptJob(wrongKeyJob, protocol.ExecElevated); err == nil {
		t.Errorf("wrong-key signature allowed under signed_elevated_only")
	}
	badParamJob := signedElev
	badParamJob.Params = map[string]string{"target": "forbidden"}
	if _, _, err := seo.evaluateScriptJob(badParamJob, protocol.ExecElevated); err == nil {
		t.Errorf("out-of-policy parameter value allowed under signed_elevated_only")
	}
	badVarJob := signedElev
	badVarJob.Vars = map[string]string{"DEPLOY_TAG": "v1", "UNDECLARED_VAR": "x"}
	if _, _, err := seo.evaluateScriptJob(badVarJob, protocol.ExecElevated); err == nil {
		t.Errorf("undeclared variable allowed under signed_elevated_only")
	}

	// 5. allow_adhoc_scripts=false: requires signed library script (with ScriptID) even for sandboxed.
	noAdhoc := localPolicy{ExecutionPolicy: PolicyFull, AllowAdhocScripts: false, ScriptSigningKeys: []ed25519.PublicKey{pub}}
	if _, _, err := noAdhoc.evaluateScriptJob(signedSandbox, protocol.ExecSandboxed); err != nil {
		t.Errorf("allow_adhoc_scripts=false refused signed library sandboxed job: %v", err)
	}
	if _, _, err := noAdhoc.evaluateScriptJob(unsignedSandbox, protocol.ExecSandboxed); err == nil {
		t.Errorf("allow_adhoc_scripts=false allowed ad-hoc job")
	}
	unsignedLib := signedSandbox
	unsignedLib.ScriptSignature = ""
	if _, _, err := noAdhoc.evaluateScriptJob(unsignedLib, protocol.ExecSandboxed); err == nil {
		t.Errorf("allow_adhoc_scripts=false allowed unsigned library script")
	}
	signedNoID := signedSandbox
	signedNoID.ScriptID = ""
	if _, _, err := noAdhoc.evaluateScriptJob(signedNoID, protocol.ExecSandboxed); err == nil {
		t.Errorf("allow_adhoc_scripts=false allowed signed script without ScriptID")
	}
	if _, _, err := noAdhoc.evaluateScriptCheck(protocol.ExecSandboxed, "", false); err == nil {
		t.Errorf("allow_adhoc_scripts=false allowed ad-hoc script check")
	}

	// 6. Local policy sandbox overrides apply even when server doesn't request them.
	strictSandbox := localPolicy{
		ExecutionPolicy:            PolicySandboxOnly,
		AllowAdhocScripts:          true,
		SandboxNetwork:             protocol.SandboxNetworkNone,
		SandboxConstrainedLanguage: true,
	}
	netMode, clm, err := strictSandbox.evaluateScriptJob(unsignedSandbox, protocol.ExecSandboxed)
	if err != nil {
		t.Fatalf("strictSandbox evaluateScriptJob: %v", err)
	}
	if netMode != protocol.SandboxNetworkNone || !clm {
		t.Fatalf("expected local policy overrides (none, true), got (%q, %v)", netMode, clm)
	}
}

func TestLoadLocalPolicyFailClosedAndValid(t *testing.T) {
	_, _, pubB64 := genAgentSigningKey(t)

	// Valid policy file + CLI key merge.
	dir := t.TempDir()
	pfile := filepath.Join(dir, "policy.json")
	raw, _ := json.Marshal(map[string]any{
		"execution_policy":             "signed_elevated_only",
		"allow_adhoc_scripts":          false,
		"script_signing_public_keys":   []string{pubB64},
		"sandbox_network":              "none",
		"sandbox_constrained_language": true,
	})
	if err := os.WriteFile(pfile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	pol := loadLocalPolicy(pfile, true, "")
	if pol.LoadError != "" {
		t.Fatalf("valid policy failed to load: %s", pol.LoadError)
	}
	if pol.ExecutionPolicy != PolicySignedElevatedOnly || pol.AllowAdhocScripts || len(pol.ScriptSigningKeys) != 1 || pol.SandboxNetwork != "none" || !pol.SandboxConstrainedLanguage {
		t.Fatalf("unexpected loaded policy: %+v", pol)
	}
	summary := pol.inventorySummary()
	if summary["execution_policy"] != PolicySignedElevatedOnly || summary["allow_adhoc_scripts"] != false {
		t.Fatalf("unexpected inventory summary: %+v", summary)
	}

	// Missing explicit policy file -> fail closed!
	missing := loadLocalPolicy(filepath.Join(dir, "does-not-exist.json"), true, "")
	if missing.LoadError == "" || missing.ExecutionPolicy != PolicyReadOnly || missing.AllowAdhocScripts {
		t.Fatalf("missing explicit policy file did not fail closed: %+v", missing)
	}

	// Invalid JSON, unknown field typo, invalid policy value, invalid network, malformed key -> all fail closed!
	badPayloads := []string{
		`{not json`,
		`{"exection_policy":"read_only"}`,
		`{"execution_policy":"yolo"}`,
		`{"execution_policy":"sandbox_only","sandbox_network":"bridge"}`,
		`{"execution_policy":"signed_elevated_only","script_signing_public_key":"bad-key"}`,
	}
	for i, bad := range badPayloads {
		f := filepath.Join(dir, "bad-"+string(rune('a'+i))+".json")
		if err := os.WriteFile(f, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		got := loadLocalPolicy(f, true, "")
		if got.LoadError == "" || got.ExecutionPolicy != PolicyReadOnly || got.AllowAdhocScripts {
			t.Errorf("bad policy %s did not fail closed: %+v", bad, got)
		}
		if err := got.allowTerminal(); err == nil {
			t.Errorf("fail-closed policy %s allowed terminal", bad)
		}
	}

	// Symlink policy file must be refused (fail closed).
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "link-policy.json")
		if err := os.Symlink(pfile, link); err != nil {
			t.Fatal(err)
		}
		got := loadLocalPolicy(link, true, "")
		if got.LoadError == "" || !strings.Contains(got.LoadError, "symlink") {
			t.Fatalf("symlink policy did not fail closed: %+v", got)
		}
	}

	// Default when no policy file exists and no explicit path was given -> PolicyFull.
	defPol := loadLocalPolicy(filepath.Join(dir, "no-default.json"), false, pubB64)
	if defPol.LoadError != "" || defPol.ExecutionPolicy != PolicyFull || !defPol.AllowAdhocScripts || len(defPol.ScriptSigningKeys) != 1 {
		t.Fatalf("unexpected default policy: %+v", defPol)
	}
}
