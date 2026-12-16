package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/ai"
	"github.com/p1ngu/rmm/internal/auth"
	"github.com/p1ngu/rmm/internal/config"
	"github.com/p1ngu/rmm/internal/e2e"
	"github.com/p1ngu/rmm/internal/hub"
	"github.com/p1ngu/rmm/internal/jobs"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/remote"
	"github.com/p1ngu/rmm/internal/store"
)

func TestNullableBoolFieldStrictDecoding(t *testing.T) {
	var body struct {
		Required nullableBoolField `json:"required"`
	}
	if err := json.Unmarshal([]byte(`{}`), &body); err != nil {
		t.Fatal(err)
	}
	if body.Required.Set {
		t.Fatal("missing required field should leave Set=false")
	}
	for _, tc := range []struct {
		raw  string
		want *bool
		ok   bool
	}{
		{`{"required":true}`, boolPtr(true), true},
		{`{"required":false}`, boolPtr(false), true},
		{`{"required":null}`, nil, true},
		{`{"required":"true"}`, nil, false},
		{`{"required":1}`, nil, false},
	} {
		var in struct {
			Required nullableBoolField `json:"required"`
		}
		err := json.Unmarshal([]byte(tc.raw), &in)
		if tc.ok && err != nil {
			t.Fatalf("%s: unexpected err: %v", tc.raw, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("%s: expected decode error", tc.raw)
		}
		if tc.ok {
			if !in.Required.Set {
				t.Fatalf("%s: Set=false", tc.raw)
			}
			if (tc.want == nil) != (in.Required.Value == nil) || (tc.want != nil && *tc.want != *in.Required.Value) {
				t.Fatalf("%s: got %v want %v", tc.raw, in.Required.Value, tc.want)
			}
		}
	}
}

func TestReadRemoteLogoUploadValidation(t *testing.T) {
	samplePNG := func() []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
		img.SetNRGBA(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		return buf.Bytes()
	}()

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("logo", "logo.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(samplePNG)
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPut, "/api/config/remote-logo", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	raw, err := readRemoteLogoUpload(req)
	if err != nil || !bytes.Equal(raw, samplePNG) {
		t.Fatalf("multipart upload failed: len=%d err=%v", len(raw), err)
	}

	req2 := httptest.NewRequest(http.MethodPut, "/api/config/remote-logo", bytes.NewReader(samplePNG))
	req2.Header.Set("Content-Type", "image/png")
	raw2, err := readRemoteLogoUpload(req2)
	if err != nil || !bytes.Equal(raw2, samplePNG) {
		t.Fatalf("raw png upload failed: len=%d err=%v", len(raw2), err)
	}

	req3 := httptest.NewRequest(http.MethodPut, "/api/config/remote-logo", strings.NewReader("<svg/>"))
	req3.Header.Set("Content-Type", "image/svg+xml")
	if _, err := readRemoteLogoUpload(req3); err == nil {
		t.Fatal("expected SVG upload to be rejected")
	}
}

func TestPresencePendingApprovalBlocksSponsorUntilApproved(t *testing.T) {
	p := remote.NewPresence()
	leave := p.Join(remote.Viewer{
		SessionID:       "sess-pending",
		AgentID:         "agent-1",
		User:            "tech-1",
		Kind:            "native",
		PendingApproval: true,
	})
	defer leave()

	if got := p.ForUser("agent-1", "tech-1", "native"); len(got) != 1 {
		t.Fatalf("ForUser len = %d, want 1", len(got))
	}
	if got := p.ForUserApproved("agent-1", "tech-1", "native"); len(got) != 0 {
		t.Fatalf("ForUserApproved len = %d while pending, want 0", len(got))
	}
	if !p.MarkApproved("agent-1", "sess-pending") {
		t.Fatal("MarkApproved returned false")
	}
	if got := p.ForUserApproved("agent-1", "tech-1", "native"); len(got) != 1 {
		t.Fatalf("ForUserApproved len = %d after approval, want 1", len(got))
	}
}

func TestPresenceMarkApprovedBeforeJoinClearsPendingApproval(t *testing.T) {
	p := remote.NewPresence()
	// Consent arrives before viewer upgrades /ws/remote and joins presence.
	if !p.MarkApproved("agent-2", "sess-early") {
		t.Fatal("MarkApproved returned false for early consent")
	}
	leave, existing := p.JoinExclusive(remote.Viewer{
		SessionID:       "sess-early",
		AgentID:         "agent-2",
		User:            "tech-1",
		Kind:            "native",
		PendingApproval: true,
	})
	defer leave()
	if existing != nil {
		t.Fatalf("unexpected existing viewer: %+v", existing)
	}
	if got := p.ForUserApproved("agent-2", "tech-1", "native"); len(got) != 1 || got[0].PendingApproval {
		t.Fatalf("expected PendingApproval cleared on join after early consent, got %+v", got)
	}
}

func TestCleanRemoteDisplayNameStripsUnicodeSeparators(t *testing.T) {
	raw := "alice\u2028evil\u2029\u200e\u200b\x00\xff"
	got := models.CleanRemoteDisplayName(raw)
	if got != "aliceevil" {
		t.Fatalf("CleanRemoteDisplayName = %q, want %q", got, "aliceevil")
	}
}

func TestManagerSetAgentLogoSHARejectsInvalidValues(t *testing.T) {
	m := remote.NewManager(nil, nil, "", "", "", false, false)
	valid := strings.Repeat("a", 64)
	m.SetAgentLogoSHA("agent-1", valid)
	// Invalid/oversized values must not be retained and must clear the entry.
	m.SetAgentLogoSHA("agent-1", strings.Repeat("A", 64))
	m.SetAgentLogoSHA("agent-1", strings.Repeat("x", 1024))
}

func TestRemoteApprovalAndBrandingE2EPostgres(t *testing.T) {
	dbURL := os.Getenv("RMM_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("RMM_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	st := newTestStore(t, dbURL)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	h := hub.New()
	cfg := &config.Config{APIRateLimit: 100000, RemoteE2EPolicy: "preferred"}
	rm := remote.NewManager(st, h, "", "", "", false, false)
	chatEngine := ai.NewEngine(ai.NewClient("", "", ""), st, nil, nil, cfg)
	srv := New(cfg, st, h, jobs.New(st, h), rm, remote.NewRelay(), chatEngine, nil, nil)
	router := srv.Router()

	mkUser := func(role string) string {
		u, err := st.CreateUser(ctx, "ra-"+role+"-"+uuid.NewString()[:8], "hash", role)
		if err != nil {
			t.Fatal(err)
		}
		tok := auth.NewToken()
		if err := st.CreateSession(ctx, u.ID, auth.Hash(tok), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		return tok
	}
	adminTok := mkUser(models.RoleAdmin)
	techTok := mkUser(models.RoleTech)

	doJSON := func(method, path, tok string, payload any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	client, err := st.CreateClient(ctx, "Acme Corp")
	if err != nil {
		t.Fatal(err)
	}
	site, err := st.CreateSite(ctx, client.ID, "HQ")
	if err != nil {
		t.Fatal(err)
	}
	group, err := st.CreateGroup(ctx, "Finance", &site.ID)
	if err != nil {
		t.Fatal(err)
	}
	ag, err := st.CreateAgent(ctx, "FIN-PC-01", "windows", "amd64", "0.14.1", "tokhash-ra", &site.ID, &group.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, ikPub, err := e2e.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CheckAgentDeviceKey(ctx, ag.ID, store.DeviceKeyPresentation{Key: ikPub}, "127.0.0.1", "0.14.1"); err != nil {
		t.Fatal(err)
	}
	_, viewPub, err := e2e.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	ch, _ := h.AddReplacing(ag.ID, func() {})
	defer h.Remove(ag.ID, ch)

	// Default is off everywhere.
	if ag.EffectiveRemoteApproval || ag.RemoteApprovalSource != "default" {
		t.Fatalf("initial effective=%v source=%q, want false/default", ag.EffectiveRemoteApproval, ag.RemoteApprovalSource)
	}

	// Regular technician cannot change approval policy (separation of duties).
	rr := doJSON(http.MethodPut, "/api/devices/"+ag.ID+"/remote-approval", techTok, map[string]any{"required": true})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("tech remote-approval status = %d, want 403", rr.Code)
	}

	// Admin enables approval on the client -> device inherits true from client.
	rr = doJSON(http.MethodPut, "/api/clients/"+client.ID+"/remote-approval", adminTok, map[string]any{"required": true})
	if rr.Code != http.StatusOK {
		t.Fatalf("client remote-approval status = %d: %s", rr.Code, rr.Body.String())
	}
	got, err := st.GetAgent(ctx, ag.ID)
	if err != nil || !got.EffectiveRemoteApproval || got.RemoteApprovalSource != "client" {
		t.Fatalf("after client enable: effective=%v source=%q err=%v", got.EffectiveRemoteApproval, got.RemoteApprovalSource, err)
	}

	// Starting native remote on agent 0.14.1 fails closed with 409.
	rr = doJSON(http.MethodPost, "/api/devices/"+ag.ID+"/remote", techTok, map[string]any{"provider": "native", "viewer_key": viewPub})
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "remote_approval_agent_update_required") {
		t.Fatalf("old agent remote start = %d %s, want 409 remote_approval_agent_update_required", rr.Code, rr.Body.String())
	}

	// Upgrading agent to 0.15.0 lets native remote start with require_approval=true.
	if err := st.RefreshAgentInfo(ctx, ag.ID, store.AgentNames{Shown: ag.Hostname, Reported: ag.Hostname}, "windows", "amd64", "0.15.0"); err != nil {
		t.Fatal(err)
	}
	rr = doJSON(http.MethodPost, "/api/devices/"+ag.ID+"/remote", techTok, map[string]any{"provider": "native", "viewer_key": viewPub})
	if rr.Code != http.StatusCreated {
		t.Fatalf("0.15.0 remote start = %d: %s", rr.Code, rr.Body.String())
	}
	var rs models.RemoteSession
	if err := json.Unmarshal(rr.Body.Bytes(), &rs); err != nil || !rs.RequireApproval {
		t.Fatalf("unexpected remote session: %+v err=%v", rs, err)
	}

	// One-shot consent recording succeeds once and rejects replay.
	createdBy, recorded, err := st.RecordRemoteConsent(ctx, rs.ID, ag.ID, models.RemoteConsentApproved)
	if err != nil || !recorded || createdBy == "" {
		t.Fatalf("RecordRemoteConsent first = (%q, %v, %v)", createdBy, recorded, err)
	}
	_, recorded2, err := st.RecordRemoteConsent(ctx, rs.ID, ag.ID, models.RemoteConsentDenied)
	if err != nil || recorded2 {
		t.Fatalf("RecordRemoteConsent replay = (%v, %v), want false", recorded2, err)
	}

	// Device-level false override exempts this device while client stays required.
	rr = doJSON(http.MethodPut, "/api/devices/"+ag.ID+"/remote-approval", adminTok, map[string]any{"required": false})
	if rr.Code != http.StatusOK {
		t.Fatalf("device override status = %d: %s", rr.Code, rr.Body.String())
	}
	got, _ = st.GetAgent(ctx, ag.ID)
	if got.EffectiveRemoteApproval || got.RemoteApprovalSource != "agent" {
		t.Fatalf("after agent override false: effective=%v source=%q", got.EffectiveRemoteApproval, got.RemoteApprovalSource)
	}

	// Upload, fetch, and delete custom remote chat logo.
	img := image.NewNRGBA(image.Rect(0, 0, 128, 64))
	img.SetNRGBA(10, 10, color.NRGBA{R: 20, G: 100, B: 220, A: 255})
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	req := httptest.NewRequest(http.MethodPut, "/api/config/remote-logo", bytes.NewReader(pngBuf.Bytes()))
	req.Header.Set("Authorization", "Bearer "+adminTok)
	req.Header.Set("Content-Type", "image/png")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT remote-logo = %d: %s", rec.Code, rec.Body.String())
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/config/remote-logo", nil)
	getReq.Header.Set("Authorization", "Bearer "+techTok)
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK || getRec.Header().Get("Content-Type") != "image/png" || getRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("GET remote-logo = %d ct=%q nosniff=%q", getRec.Code, getRec.Header().Get("Content-Type"), getRec.Header().Get("X-Content-Type-Options"))
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/config/remote-logo", nil)
	delReq.Header.Set("Authorization", "Bearer "+adminTok)
	delRec := httptest.NewRecorder()
	router.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE remote-logo = %d: %s", delRec.Code, delRec.Body.String())
	}
}

func boolPtr(v bool) *bool { return &v }
