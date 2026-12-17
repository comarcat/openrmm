package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
)

func TestScriptSignatureEndpointsAndEditRevocationIntegration(t *testing.T) {
	f := newScriptFixture(t)
	ctx := context.Background()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	sc, err := f.store.CreateScript(ctx, &models.Script{
		Name:          "Restart nginx",
		Shell:         models.ShellBash,
		Body:          "systemctl restart nginx",
		ExecutionMode: models.ExecElevated,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Fetch canonical signing payload.
	res := f.do(http.MethodGet, "/api/scripts/"+sc.ID+"/signing-payload", "")
	if res.Code != http.StatusOK {
		t.Fatalf("GET signing-payload: status=%d body=%s", res.Code, res.Body.String())
	}
	var payloadResp struct {
		ScriptID      string                          `json:"script_id"`
		ContentHash   string                          `json:"content_hash"`
		Digest        string                          `json:"digest"`
		Payload       protocol.ScriptSignaturePayload `json:"payload"`
		CanonicalJSON string                          `json:"canonical_json"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &payloadResp); err != nil {
		t.Fatalf("decode signing-payload: %v", err)
	}
	if payloadResp.ScriptID != sc.ID || payloadResp.ContentHash != sc.ContentHash || payloadResp.Payload.ExecutionMode != models.ExecElevated {
		t.Fatalf("unexpected signing-payload response: %+v", payloadResp)
	}

	sig, err := protocol.SignScriptPayload(payloadResp.Payload, priv)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Security regressions: bad signature format, missing content_hash, and stale content_hash are refused.
	if r := f.do(http.MethodPut, "/api/scripts/"+sc.ID+"/signature", `{"signature":"rmm-ed25519-sha256-v1 AAAA","content_hash":"`+sc.ContentHash+`"}`); r.Code != http.StatusBadRequest {
		t.Errorf("wrong signature prefix status=%d want 400", r.Code)
	}
	if r := f.do(http.MethodPut, "/api/scripts/"+sc.ID+"/signature", `{"signature":"`+sig+`"}`); r.Code != http.StatusBadRequest {
		t.Errorf("missing content_hash status=%d want 400", r.Code)
	}
	if r := f.do(http.MethodPut, "/api/scripts/"+sc.ID+"/signature", `{"signature":"`+sig+`","content_hash":"stale-hash"}`); r.Code != http.StatusConflict {
		t.Errorf("stale content_hash status=%d want 409", r.Code)
	}

	// 3. Security regression: pending AI-proposed script cannot be signed before approval.
	pendingSc, err := f.store.CreateScript(ctx, &models.Script{
		Name:          "Pending AI script",
		Shell:         models.ShellBash,
		Body:          "echo hi",
		ExecutionMode: models.ExecSandboxed,
		ProposedBy:    "ai:u1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if r := f.do(http.MethodPut, "/api/scripts/"+pendingSc.ID+"/signature", `{"signature":"`+sig+`","content_hash":"`+pendingSc.ContentHash+`"}`); r.Code != http.StatusConflict {
		t.Errorf("signing pending script status=%d want 409", r.Code)
	}

	// 4. Legitimate control: attach signature and verify audit + stored fields.
	res = f.do(http.MethodPut, "/api/scripts/"+sc.ID+"/signature", `{"signature":"`+sig+`","content_hash":"`+sc.ContentHash+`"}`)
	if res.Code != http.StatusOK {
		t.Fatalf("PUT signature control: status=%d body=%s", res.Code, res.Body.String())
	}
	var signedOut models.Script
	if err := json.Unmarshal(res.Body.Bytes(), &signedOut); err != nil {
		t.Fatal(err)
	}
	if !signedOut.Signed || signedOut.Signature != sig || signedOut.SignedBy == nil {
		t.Fatalf("expected signed script, got %+v", signedOut)
	}
	if f.audit("script.signature.set") == nil {
		t.Errorf("missing script.signature.set audit entry")
	}

	// 5. Security regression: editing the script body atomically revokes the signature and audits revocation.
	editBody, _ := json.Marshal(map[string]any{
		"name":           sc.Name,
		"shell":          sc.Shell,
		"body":           "systemctl restart caddy",
		"execution_mode": sc.ExecutionMode,
	})
	res = f.do(http.MethodPut, "/api/scripts/"+sc.ID, string(editBody))
	if res.Code != http.StatusOK {
		t.Fatalf("PUT script edit: status=%d body=%s", res.Code, res.Body.String())
	}
	var afterEdit models.Script
	if err := json.Unmarshal(res.Body.Bytes(), &afterEdit); err != nil {
		t.Fatal(err)
	}
	if afterEdit.Signed || afterEdit.Signature != "" || afterEdit.SignedHash != "" {
		t.Fatalf("editing body did not revoke signature: %+v", afterEdit)
	}
	if f.audit("script.signature.revoked") == nil {
		t.Errorf("missing script.signature.revoked audit entry")
	}

	// 6. Re-sign and explicitly clear with DELETE.
	p2, _ := afterEdit.SigningPayload()
	sig2, _ := protocol.SignScriptPayload(p2, priv)
	if r := f.do(http.MethodPut, "/api/scripts/"+sc.ID+"/signature", `{"signature":"`+sig2+`","content_hash":"`+afterEdit.ContentHash+`"}`); r.Code != http.StatusOK {
		t.Fatalf("re-sign failed: %d %s", r.Code, r.Body.String())
	}
	res = f.do(http.MethodDelete, "/api/scripts/"+sc.ID+"/signature", "")
	if res.Code != http.StatusOK {
		t.Fatalf("DELETE signature: status=%d body=%s", res.Code, res.Body.String())
	}
	var cleared models.Script
	if err := json.Unmarshal(res.Body.Bytes(), &cleared); err != nil {
		t.Fatal(err)
	}
	if cleared.Signed || cleared.Signature != "" {
		t.Fatalf("DELETE did not clear signature: %+v", cleared)
	}
	if f.audit("script.signature.clear") == nil {
		t.Errorf("missing script.signature.clear audit entry")
	}
}
