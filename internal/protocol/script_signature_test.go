package protocol

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func testScriptKeypair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	return pub, priv
}

func TestScriptSignatureCanonicalOrderAndRoundTrip(t *testing.T) {
	pub, priv := testScriptKeypair(t)

	p1 := ScriptSignaturePayload{
		Shell:         "bash",
		ExecutionMode: ExecElevated,
		Body:          "echo \"a < b && c > d\"\n",
		Params: []ScriptParamDef{
			{Name: "service", Kind: "enum", Values: []string{"nginx", "caddy"}},
			{Name: "action", Kind: "pattern", Pattern: "start|restart"},
		},
		Variables: []string{"Z_VAR", "A_VAR"},
	}
	// Identical semantic payload with different param/var input order and explicit version.
	p2 := ScriptSignaturePayload{
		Version:       ScriptSignatureVersion,
		Shell:         "bash",
		ExecutionMode: ExecElevated,
		Body:          "echo \"a < b && c > d\"\n",
		Params: []ScriptParamDef{
			{Name: "action", Kind: "pattern", Pattern: "start|restart"},
			{Name: "service", Kind: "enum", Values: []string{"nginx", "caddy"}},
		},
		Variables: []string{"A_VAR", "Z_VAR"},
	}

	raw1, err := CanonicalScriptPayloadJSON(p1)
	if err != nil {
		t.Fatalf("CanonicalScriptPayloadJSON(p1): %v", err)
	}
	raw2, err := CanonicalScriptPayloadJSON(p2)
	if err != nil {
		t.Fatalf("CanonicalScriptPayloadJSON(p2): %v", err)
	}
	if string(raw1) != string(raw2) {
		t.Fatalf("canonical JSON mismatch:\n%s\nvs\n%s", raw1, raw2)
	}
	if !strings.Contains(string(raw1), "a < b && c > d") {
		t.Fatalf("HTML characters must not be escaped in canonical payload: %s", raw1)
	}

	sig, err := SignScriptPayload(p1, priv)
	if err != nil {
		t.Fatalf("SignScriptPayload: %v", err)
	}
	if !strings.HasPrefix(sig, ScriptSignatureVersion+" ") {
		t.Fatalf("unexpected signature prefix: %q", sig)
	}

	// Legitimate control: verifies under the matching public key regardless of input ordering.
	matched, err := VerifyScriptSignature(p2, sig, []ed25519.PublicKey{pub})
	if err != nil {
		t.Fatalf("VerifyScriptSignature control failed: %v", err)
	}
	if !matched.Equal(pub) {
		t.Fatalf("matched wrong key")
	}

	// Security regressions: any single-field tamper or wrong key must be rejected.
	tamperedCases := []struct {
		name string
		mod  func(p *ScriptSignaturePayload)
	}{
		{"body", func(p *ScriptSignaturePayload) { p.Body += "# extra\n" }},
		{"shell", func(p *ScriptSignaturePayload) { p.Shell = "sh" }},
		{"execution_mode", func(p *ScriptSignaturePayload) { p.ExecutionMode = ExecSandboxed }},
		{"param_allowlist", func(p *ScriptSignaturePayload) { p.Params[0].Values = append(p.Params[0].Values, "sshd") }},
		{"param_pattern", func(p *ScriptSignaturePayload) { p.Params[1].Pattern = ".*" }},
		{"variables", func(p *ScriptSignaturePayload) { p.Variables = append(p.Variables, "EXTRA_SECRET") }},
	}
	for _, tc := range tamperedCases {
		cp := p2
		cp.Params = append([]ScriptParamDef(nil), p2.Params...)
		cp.Params[0].Values = append([]string(nil), p2.Params[0].Values...)
		cp.Variables = append([]string(nil), p2.Variables...)
		tc.mod(&cp)
		if _, err := VerifyScriptSignature(cp, sig, []ed25519.PublicKey{pub}); err == nil {
			t.Errorf("tampered %s unexpectedly verified", tc.name)
		}
	}

	otherPub, _ := testScriptKeypair(t)
	if _, err := VerifyScriptSignature(p2, sig, []ed25519.PublicKey{otherPub}); err == nil {
		t.Errorf("signature verified under unrelated key")
	}
	if _, err := VerifyScriptSignature(p2, sig, nil); err == nil {
		t.Errorf("signature verified with empty key set")
	}

	// Domain separation: binary update signature header must never be accepted.
	rawSig, err := ParseScriptSignature(sig)
	if err != nil {
		t.Fatalf("ParseScriptSignature: %v", err)
	}
	updateStyle := "rmm-ed25519-sha256-v1 " + base64.StdEncoding.EncodeToString(rawSig)
	if _, err := VerifyScriptSignature(p2, updateStyle, []ed25519.PublicKey{pub}); err == nil {
		t.Errorf("binary update signature prefix unexpectedly accepted")
	}
}

func TestValidateSignedRunInputs(t *testing.T) {
	p := ScriptSignaturePayload{
		Version:       ScriptSignatureVersion,
		Shell:         "bash",
		ExecutionMode: ExecElevated,
		Body:          "echo ok",
		Params: []ScriptParamDef{
			{Name: "service", Kind: "enum", Values: []string{"nginx", "caddy"}},
			{Name: "unit", Kind: "pattern", Pattern: `[a-z0-9_-]{1,16}`},
		},
		Variables: []string{"API_ENDPOINT"},
	}

	// Legitimate control: declared params match schema; declared user var + built-in RMM_* var allowed.
	if err := ValidateSignedRunInputs(p,
		map[string]string{"service": "nginx", "unit": "worker_01"},
		map[string]string{"API_ENDPOINT": "https://example.invalid", "RMM_AGENT_ID": "a1"},
	); err != nil {
		t.Fatalf("valid signed run inputs rejected: %v", err)
	}

	// Security regressions: out-of-policy params, undeclared params, missing params, control chars, undeclared vars.
	badCases := []struct {
		name   string
		params map[string]string
		vars   map[string]string
	}{
		{
			name:   "enum_bypass",
			params: map[string]string{"service": "sshd", "unit": "worker_01"},
		},
		{
			name:   "pattern_bypass",
			params: map[string]string{"service": "nginx", "unit": "worker;rm -rf /"},
		},
		{
			name:   "undeclared_param",
			params: map[string]string{"service": "nginx", "unit": "worker_01", "extra": "x"},
		},
		{
			name:   "missing_required_param",
			params: map[string]string{"service": "nginx"},
		},
		{
			name:   "control_char_in_param",
			params: map[string]string{"service": "nginx", "unit": "worker\n01"},
		},
		{
			name:   "undeclared_user_var",
			params: map[string]string{"service": "nginx", "unit": "worker_01"},
			vars:   map[string]string{"API_ENDPOINT": "ok", "SMUGGLED_SECRET": "leak"},
		},
	}
	for _, tc := range badCases {
		if err := ValidateSignedRunInputs(p, tc.params, tc.vars); err == nil {
			t.Errorf("%s: expected rejection, got nil", tc.name)
		}
	}
}

func TestDecodeEd25519PublicKeys(t *testing.T) {
	pub1, _ := testScriptKeypair(t)
	pub2, _ := testScriptKeypair(t)

	keys, err := DecodeEd25519PublicKeys([]string{
		base64.StdEncoding.EncodeToString(pub1) + "," + hex.EncodeToString(pub2),
		base64.StdEncoding.EncodeToString(pub1), // duplicate is deduplicated
	})
	if err != nil {
		t.Fatalf("DecodeEd25519PublicKeys valid: %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("got %d keys, want 2", len(keys))
	}

	// Malformed key must fail closed rather than silently shrinking the key set.
	if _, err := DecodeEd25519PublicKeys([]string{base64.StdEncoding.EncodeToString(pub1), "not-a-valid-key"}); err == nil {
		t.Errorf("expected error for malformed key")
	}
	if _, err := DecodeEd25519PublicKeys([]string{base64.StdEncoding.EncodeToString([]byte("short"))}); err == nil {
		t.Errorf("expected error for wrong-length key")
	}
}
