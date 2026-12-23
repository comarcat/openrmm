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
	"github.com/gorilla/websocket"

	"github.com/p1ngu/rmm/internal/ai"
	"github.com/p1ngu/rmm/internal/auth"
	"github.com/p1ngu/rmm/internal/config"
	"github.com/p1ngu/rmm/internal/e2e"
	"github.com/p1ngu/rmm/internal/hub"
	"github.com/p1ngu/rmm/internal/jobs"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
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

	mkUser := func(role string) (string, string) {
		u, err := st.CreateUser(ctx, "ra-"+role+"-"+uuid.NewString()[:8], "hash", role)
		if err != nil {
			t.Fatal(err)
		}
		tok := auth.NewToken()
		if err := st.CreateSession(ctx, u.ID, auth.Hash(tok), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		return u.ID, tok
	}
	adminUserID, adminTok := mkUser(models.RoleAdmin)
	techUserID, techTok := mkUser(models.RoleTech)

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

	// External desktop providers (meshcentral, rustdesk) are refused with 409
	// remote_approval_native_only while effective_remote_approval is true.
	rm.UpdateMeshConfig("https://mesh.example.test", "", "", true)
	rm.SetRustDeskEnabled(true)
	for _, extProvider := range []string{"meshcentral", "rustdesk"} {
		rr = doJSON(http.MethodPost, "/api/devices/"+ag.ID+"/remote", techTok, map[string]any{"provider": extProvider})
		if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "remote_approval_native_only") {
			t.Fatalf("%s on approval-required device = %d %s, want 409 remote_approval_native_only", extProvider, rr.Code, rr.Body.String())
		}
	}

	// Separation of duties: a custom role with clients.manage + devices.remote
	// (without devices.remote.approval) cannot bypass required approval by
	// unfiling/moving the device or deleting the client/department.
	orgRoleKey := "org-mgr-" + uuid.NewString()[:8]
	if _, err := st.CreateRole(ctx, &models.Role{
		Key:         orgRoleKey,
		Name:        "Org Manager",
		Description: "clients.manage without devices.remote.approval",
		Permissions: []string{models.PermClientsView, models.PermClientsManage, models.PermDevicesView, models.PermDevicesRemote},
	}); err != nil {
		t.Fatal(err)
	}
	_, orgMgrTok := mkUser(orgRoleKey)
	otherClient, err := st.CreateClient(ctx, "Unprotected Corp")
	if err != nil {
		t.Fatal(err)
	}
	otherSite, err := st.CreateSite(ctx, otherClient.ID, "Open Site")
	if err != nil {
		t.Fatal(err)
	}
	if rr := doJSON(http.MethodPatch, "/api/devices/"+ag.ID+"/site", orgMgrTok, map[string]any{"site_id": nil}); rr.Code != http.StatusForbidden {
		t.Fatalf("unfile site without devices.remote.approval = %d, want 403", rr.Code)
	}
	if rr := doJSON(http.MethodPatch, "/api/devices/"+ag.ID+"/site", orgMgrTok, map[string]any{"site_id": otherSite.ID}); rr.Code != http.StatusForbidden {
		t.Fatalf("move to unprotected site without devices.remote.approval = %d, want 403", rr.Code)
	}
	if rr := doJSON(http.MethodPost, "/api/devices/bulk/move", orgMgrTok, map[string]any{"agent_ids": []string{ag.ID}, "site_id": otherSite.ID}); rr.Code != http.StatusForbidden {
		t.Fatalf("bulk move to unprotected site without devices.remote.approval = %d, want 403", rr.Code)
	}
	if rr := doJSON(http.MethodDelete, "/api/clients/"+client.ID, orgMgrTok, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("delete approval-requiring client without devices.remote.approval = %d, want 403", rr.Code)
	}
	// Legitimate control: moving to a site that also enforces approval succeeds.
	if rr := doJSON(http.MethodPut, "/api/sites/"+otherSite.ID+"/remote-approval", adminTok, map[string]any{"required": true}); rr.Code != http.StatusOK {
		t.Fatalf("enable approval on otherSite = %d: %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(http.MethodPatch, "/api/devices/"+ag.ID+"/site", orgMgrTok, map[string]any{"site_id": otherSite.ID}); rr.Code != http.StatusOK {
		t.Fatalf("move to approval-enforcing site = %d: %s, want 200", rr.Code, rr.Body.String())
	}
	if rr := doJSON(http.MethodPatch, "/api/devices/"+ag.ID+"/site", orgMgrTok, map[string]any{"site_id": site.ID}); rr.Code != http.StatusOK {
		t.Fatalf("move back to original approval-enforcing site = %d: %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(http.MethodPatch, "/api/devices/"+ag.ID+"/group", adminTok, map[string]any{"group_id": group.ID}); rr.Code != http.StatusOK {
		t.Fatalf("reattach group = %d: %s", rr.Code, rr.Body.String())
	}
	// Move approval policy to the department level -> orgMgr cannot remove group or delete department.
	if rr := doJSON(http.MethodPut, "/api/clients/"+client.ID+"/remote-approval", adminTok, map[string]any{"required": nil}); rr.Code != http.StatusOK {
		t.Fatalf("clear client approval = %d", rr.Code)
	}
	if rr := doJSON(http.MethodPut, "/api/groups/"+group.ID+"/remote-approval", adminTok, map[string]any{"required": true}); rr.Code != http.StatusOK {
		t.Fatalf("set group approval = %d", rr.Code)
	}
	if rr := doJSON(http.MethodPatch, "/api/devices/"+ag.ID+"/group", orgMgrTok, map[string]any{"group_id": nil}); rr.Code != http.StatusForbidden {
		t.Fatalf("clear group lowering approval = %d, want 403", rr.Code)
	}
	if rr := doJSON(http.MethodDelete, "/api/groups/"+group.ID, orgMgrTok, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("delete approval-requiring group = %d, want 403", rr.Code)
	}
	// Restore client-level approval and clear group override for remaining assertions.
	if rr := doJSON(http.MethodPut, "/api/clients/"+client.ID+"/remote-approval", adminTok, map[string]any{"required": true}); rr.Code != http.StatusOK {
		t.Fatalf("restore client approval = %d", rr.Code)
	}
	if rr := doJSON(http.MethodPut, "/api/groups/"+group.ID+"/remote-approval", adminTok, map[string]any{"required": nil}); rr.Code != http.StatusOK {
		t.Fatalf("clear group approval = %d", rr.Code)
	}

	// Replacing an approved native session that sponsors a live guest on an
	// approval-required device immediately evicts the guest so it cannot stay
	// connected while the replacement session awaits end-user consent; remote
	// chat on a pending session is also refused with 403.
	s1Leave := srv.presence.Join(remote.Viewer{
		SessionID:       rs.ID,
		AgentID:         ag.ID,
		User:            techUserID,
		Kind:            "native",
		E2E:             true,
		PendingApproval: false,
		Since:           time.Now().UTC(),
	})
	defer s1Leave()
	guestShareID := uuid.NewString()
	guestSessID := uuid.NewString()
	srv.guests.start(&guestSession{
		shareID:   guestShareID,
		sessionID: guestSessID,
		agentID:   ag.ID,
		sponsor:   techUserID,
		name:      "Guest Bob",
		e2e:       true,
	})
	rr = doJSON(http.MethodPost, "/api/devices/"+ag.ID+"/remote", techTok, map[string]any{
		"provider":   "native",
		"viewer_key": viewPub,
		"replace":    true,
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("replace native remote start = %d: %s", rr.Code, rr.Body.String())
	}
	if srv.guests.owns(guestShareID, guestSessID) {
		t.Fatal("live guest was not evicted when approved sponsor session was replaced by approval-gated session")
	}
	var rs2 models.RemoteSession
	if err := json.Unmarshal(rr.Body.Bytes(), &rs2); err != nil || !rs2.RequireApproval {
		t.Fatalf("unexpected replacement session: %+v err=%v", rs2, err)
	}
	s2Leave := srv.presence.Join(remote.Viewer{
		SessionID:       rs2.ID,
		AgentID:         ag.ID,
		User:            adminUserID,
		Kind:            "native",
		E2E:             true,
		PendingApproval: true,
		Since:           time.Now().UTC(),
	})
	defer s2Leave()
	if rr := doJSON(http.MethodPost, "/api/devices/"+ag.ID+"/remote-chat", adminTok, map[string]any{
		"session_id": rs2.ID,
		"kid":        "kid-pending",
		"cursor":     0,
	}); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "active encrypted desktop session") {
		t.Fatalf("technician remote-chat while PendingApproval = %d %s, want 403 active encrypted desktop session", rr.Code, rr.Body.String())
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

	// Lower-level OFF override matrix: clear agent override -> inherits client=true;
	// setting site=false disables approval for inherited devices below it even though client=true.
	if rr := doJSON(http.MethodPut, "/api/devices/"+ag.ID+"/remote-approval", adminTok, map[string]any{"required": nil}); rr.Code != http.StatusOK {
		t.Fatalf("clear device override = %d: %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(http.MethodPut, "/api/sites/"+site.ID+"/remote-approval", adminTok, map[string]any{"required": false}); rr.Code != http.StatusOK {
		t.Fatalf("site override false = %d: %s", rr.Code, rr.Body.String())
	}
	got, _ = st.GetAgent(ctx, ag.ID)
	if got.EffectiveRemoteApproval || got.RemoteApprovalSource != "site" {
		t.Fatalf("after site=false override with client=true: effective=%v source=%q, want false/site", got.EffectiveRemoteApproval, got.RemoteApprovalSource)
	}
	// Department=true overrides site=false for devices in that department, and department=false overrides client=true when site inherits.
	if rr := doJSON(http.MethodPut, "/api/groups/"+group.ID+"/remote-approval", adminTok, map[string]any{"required": true}); rr.Code != http.StatusOK {
		t.Fatalf("group override true = %d: %s", rr.Code, rr.Body.String())
	}
	got, _ = st.GetAgent(ctx, ag.ID)
	if !got.EffectiveRemoteApproval || got.RemoteApprovalSource != "group" {
		t.Fatalf("after group=true over site=false: effective=%v source=%q, want true/group", got.EffectiveRemoteApproval, got.RemoteApprovalSource)
	}
	if rr := doJSON(http.MethodPut, "/api/sites/"+site.ID+"/remote-approval", adminTok, map[string]any{"required": nil}); rr.Code != http.StatusOK {
		t.Fatalf("site reset inherit = %d: %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(http.MethodPut, "/api/groups/"+group.ID+"/remote-approval", adminTok, map[string]any{"required": false}); rr.Code != http.StatusOK {
		t.Fatalf("group override false = %d: %s", rr.Code, rr.Body.String())
	}
	got, _ = st.GetAgent(ctx, ag.ID)
	if got.EffectiveRemoteApproval || got.RemoteApprovalSource != "group" {
		t.Fatalf("after group=false over client=true: effective=%v source=%q, want false/group", got.EffectiveRemoteApproval, got.RemoteApprovalSource)
	}

	// Bulk device approval endpoint: tech without permission gets 403; admin updates selected devices atomically.
	if rr := doJSON(http.MethodPost, "/api/devices/bulk/remote-approval", techTok, map[string]any{
		"agent_ids": []string{ag.ID},
		"required":  true,
	}); rr.Code != http.StatusForbidden {
		t.Fatalf("tech bulk remote approval = %d, want 403", rr.Code)
	}
	if rr := doJSON(http.MethodPost, "/api/devices/bulk/remote-approval", adminTok, map[string]any{
		"agent_ids": []string{ag.ID},
		"required":  true,
	}); rr.Code != http.StatusOK {
		t.Fatalf("admin bulk remote approval = %d: %s", rr.Code, rr.Body.String())
	}
	got, _ = st.GetAgent(ctx, ag.ID)
	if !got.EffectiveRemoteApproval || got.RemoteApprovalSource != "agent" {
		t.Fatalf("after bulk agent=true: effective=%v source=%q", got.EffectiveRemoteApproval, got.RemoteApprovalSource)
	}

	// MCP / AI proposal lifecycle: AI proposes turning off approval on the site, changes NOTHING until human approves.
	if rr := doJSON(http.MethodPut, "/api/groups/"+group.ID+"/remote-approval", adminTok, map[string]any{"required": nil}); rr.Code != http.StatusOK {
		t.Fatalf("reset group = %d", rr.Code)
	}
	if rr := doJSON(http.MethodPut, "/api/devices/"+ag.ID+"/remote-approval", adminTok, map[string]any{"required": nil}); rr.Code != http.StatusOK {
		t.Fatalf("reset device = %d", rr.Code)
	}
	mcpAdminTC := ai.ToolContext{
		Store:       st,
		Actor:       "mcp:admin",
		Channel:     ai.ChannelMCP,
		Permissions: map[string]bool{models.PermDevicesRemoteApproval: true},
	}
	propRes := ai.Execute(ctx, mcpAdminTC, "propose_remote_approval", json.RawMessage(`{
		"scope_type":"site",
		"target_id":"`+site.ID+`",
		"policy":"not_required",
		"reason":"Site devices are headless kiosks"
	}`))
	var propOut struct {
		ProposalID string `json:"proposal_id"`
		Status     string `json:"status"`
		Error      string `json:"error"`
	}
	if err := json.Unmarshal([]byte(propRes.Output), &propOut); err != nil || propOut.Error != "" || propOut.ProposalID == "" || propOut.Status != "awaiting_approval" {
		t.Fatalf("MCP propose_remote_approval failed: %s", propRes.Output)
	}
	// Verify NOTHING changed in DB while awaiting approval!
	got, _ = st.GetAgent(ctx, ag.ID)
	if !got.EffectiveRemoteApproval || got.RemoteApprovalSource != "client" {
		t.Fatalf("proposal unexpectedly mutated policy before approval: effective=%v source=%q", got.EffectiveRemoteApproval, got.RemoteApprovalSource)
	}
	// Tech without devices.remote.approval cannot approve or reject the proposal.
	if rr := doJSON(http.MethodPost, "/api/remote-approval-proposals/"+propOut.ProposalID+"/approve", techTok, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("tech approve proposal = %d, want 403", rr.Code)
	}
	if rr := doJSON(http.MethodPost, "/api/remote-approval-proposals/"+propOut.ProposalID+"/reject", techTok, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("tech reject proposal = %d, want 403", rr.Code)
	}
	// Scoped user cannot see or decide an out-of-scope proposal (returns 404).
	otherClient2, err := st.CreateClient(ctx, "Other Co "+uuid.NewString()[:8])
	if err != nil {
		t.Fatalf("create other client: %v", err)
	}
	scopedUser, err := st.CreateUserWithScopes(ctx, "scoped-appr-"+uuid.NewString()[:6], "hash", models.RoleAdmin,
		[]models.UserScope{{ScopeType: models.ScopeClient, ScopeID: otherClient2.ID}})
	if err != nil {
		t.Fatalf("create scoped admin: %v", err)
	}
	scopedUserID := scopedUser.ID
	scopedTok := auth.NewToken()
	if err := st.CreateSession(ctx, scopedUserID, auth.Hash(scopedTok), time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create scoped session: %v", err)
	}
	// Scoped MCP credential cannot propose for an out-of-scope site.
	mcpScopedTC := ai.ToolContext{
		Store:       st,
		Actor:       "mcp:scoped-appr",
		ScopeUserID: scopedUserID,
		Channel:     ai.ChannelMCP,
		Permissions: map[string]bool{models.PermDevicesRemoteApproval: true},
	}
	if out := ai.Execute(ctx, mcpScopedTC, "propose_remote_approval", json.RawMessage(`{"scope_type":"site","target_id":"`+site.ID+`","policy":"not_required","reason":"unauthorized"}`)).Output; !strings.Contains(out, "outside your access scope") {
		t.Fatalf("scoped MCP propose out-of-scope site = %s, want outside scope error", out)
	}
	if rr := doJSON(http.MethodPost, "/api/remote-approval-proposals/"+propOut.ProposalID+"/approve", scopedTok, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("scoped user approve out-of-scope proposal = %d, want 404", rr.Code)
	}
	if rr := doJSON(http.MethodGet, "/api/remote-approval-proposals?status=awaiting_approval", scopedTok, nil); rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), propOut.ProposalID) {
		t.Fatalf("scoped user list leaked out-of-scope proposal: %d %s", rr.Code, rr.Body.String())
	}
	// Admin sees, approves once (applies site=false override), and second approval returns 409 Conflict.
	if rr := doJSON(http.MethodGet, "/api/remote-approval-proposals?status=awaiting_approval", adminTok, nil); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), propOut.ProposalID) {
		t.Fatalf("admin list missing proposal: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(http.MethodPost, "/api/remote-approval-proposals/"+propOut.ProposalID+"/approve", adminTok, nil); rr.Code != http.StatusOK {
		t.Fatalf("admin approve proposal = %d: %s", rr.Code, rr.Body.String())
	}
	got, _ = st.GetAgent(ctx, ag.ID)
	if got.EffectiveRemoteApproval || got.RemoteApprovalSource != "site" {
		t.Fatalf("after approving site=not_required proposal: effective=%v source=%q, want false/site", got.EffectiveRemoteApproval, got.RemoteApprovalSource)
	}
	if rr := doJSON(http.MethodPost, "/api/remote-approval-proposals/"+propOut.ProposalID+"/approve", adminTok, nil); rr.Code != http.StatusConflict {
		t.Fatalf("double-approve proposal = %d, want 409", rr.Code)
	}
	// Bulk agent proposal rejected leaves device untouched.
	bulkPropRes := ai.Execute(ctx, mcpAdminTC, "propose_remote_approval", json.RawMessage(`{
		"scope_type":"agent",
		"agent_ids":["`+ag.ID+`"],
		"policy":"required",
		"reason":"Protect workstation"
	}`))
	var bulkPropOut struct {
		ProposalID string `json:"proposal_id"`
	}
	if err := json.Unmarshal([]byte(bulkPropRes.Output), &bulkPropOut); err != nil || bulkPropOut.ProposalID == "" {
		t.Fatalf("MCP bulk agent proposal failed: %s", bulkPropRes.Output)
	}
	if rr := doJSON(http.MethodPost, "/api/remote-approval-proposals/"+bulkPropOut.ProposalID+"/reject", adminTok, nil); rr.Code != http.StatusOK {
		t.Fatalf("admin reject proposal = %d: %s", rr.Code, rr.Body.String())
	}
	got, _ = st.GetAgent(ctx, ag.ID)
	if got.EffectiveRemoteApproval {
		t.Fatalf("rejected proposal unexpectedly enabled approval on device")
	}

	// Hardening regression 1: static API token (actor=="api") cannot approve or reject proposals.
	apiTokRaw := auth.NewToken()
	if _, err := st.CreateAPIToken(ctx, auth.Hash(apiTokRaw), "mcp-static", models.RoleAdmin, nil, nil); err != nil {
		t.Fatalf("create static api token: %v", err)
	}
	apiBlockRes := ai.Execute(ctx, mcpAdminTC, "propose_remote_approval", json.RawMessage(`{
		"scope_type":"agent",
		"agent_ids":["`+ag.ID+`"],
		"policy":"required",
		"reason":"Verify\u202e static API token cannot self-approve"
	}`))
	var apiBlockOut struct {
		ProposalID string `json:"proposal_id"`
	}
	if err := json.Unmarshal([]byte(apiBlockRes.Output), &apiBlockOut); err != nil || apiBlockOut.ProposalID == "" {
		t.Fatalf("propose for api token test failed: %s", apiBlockRes.Output)
	}
	if stored, err := st.GetRemoteApprovalProposal(ctx, apiBlockOut.ProposalID); err != nil || strings.ContainsRune(stored.Reason, '\u202e') {
		t.Fatalf("stored proposal reason was not sanitized against bidi override: err=%v reason=%q", err, stored.Reason)
	}
	if rr := doJSON(http.MethodPost, "/api/remote-approval-proposals/"+apiBlockOut.ProposalID+"/approve", apiTokRaw, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("static API token approve proposal = %d, want 403", rr.Code)
	}
	if rr := doJSON(http.MethodPost, "/api/remote-approval-proposals/"+apiBlockOut.ProposalID+"/reject", apiTokRaw, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("static API token reject proposal = %d, want 403", rr.Code)
	}

	// Hardening regression 2: per-scope view permissions on GET /api/remote-approval-proposals
	// + decided_by/result redaction for non-deciders + rich agent/impact metadata.
	orgViewPropRes := ai.Execute(ctx, mcpAdminTC, "propose_remote_approval", json.RawMessage(`{
		"scope_type":"site",
		"target_id":"`+site.ID+`",
		"policy":"required",
		"reason":"Require approval on site"
	}`))
	var orgViewPropOut struct {
		ProposalID string `json:"proposal_id"`
	}
	if err := json.Unmarshal([]byte(orgViewPropRes.Output), &orgViewPropOut); err != nil || orgViewPropOut.ProposalID == "" {
		t.Fatalf("propose site for view test failed: %s", orgViewPropRes.Output)
	}
	clientsOnlyRole, err := st.CreateRole(ctx, &models.Role{
		Key:         "clients_only_" + uuid.NewString()[:6],
		Name:        "Clients Only",
		Permissions: []string{models.PermClientsView},
	})
	if err != nil {
		t.Fatalf("create clients-only role: %v", err)
	}
	clientsOnlyUser, err := st.CreateUserWithScopes(ctx, "cl-view-"+uuid.NewString()[:6], "hash", clientsOnlyRole.Key, nil)
	if err != nil {
		t.Fatalf("create clients-only user: %v", err)
	}
	clientsOnlyTok := auth.NewToken()
	if err := st.CreateSession(ctx, clientsOnlyUser.ID, auth.Hash(clientsOnlyTok), time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("session clients-only: %v", err)
	}
	devicesOnlyRole, err := st.CreateRole(ctx, &models.Role{
		Key:         "devices_only_" + uuid.NewString()[:6],
		Name:        "Devices Only",
		Permissions: []string{models.PermDevicesView},
	})
	if err != nil {
		t.Fatalf("create devices-only role: %v", err)
	}
	devicesOnlyUser, err := st.CreateUserWithScopes(ctx, "dev-view-"+uuid.NewString()[:6], "hash", devicesOnlyRole.Key, nil)
	if err != nil {
		t.Fatalf("create devices-only user: %v", err)
	}
	devicesOnlyTok := auth.NewToken()
	if err := st.CreateSession(ctx, devicesOnlyUser.ID, auth.Hash(devicesOnlyTok), time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("session devices-only: %v", err)
	}
	if rr := doJSON(http.MethodGet, "/api/remote-approval-proposals?status=awaiting_approval", clientsOnlyTok, nil); rr.Code != http.StatusOK ||
		!strings.Contains(rr.Body.String(), orgViewPropOut.ProposalID) || strings.Contains(rr.Body.String(), apiBlockOut.ProposalID) {
		t.Fatalf("clients.view-only proposal list violated scope isolation: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(http.MethodGet, "/api/remote-approval-proposals?status=awaiting_approval", devicesOnlyTok, nil); rr.Code != http.StatusOK ||
		!strings.Contains(rr.Body.String(), apiBlockOut.ProposalID) || strings.Contains(rr.Body.String(), orgViewPropOut.ProposalID) {
		t.Fatalf("devices.view-only proposal list violated scope isolation: %d %s", rr.Code, rr.Body.String())
	}
	// Verify rich agent payload + per-device audit entries when approving an agent proposal.
	if rr := doJSON(http.MethodGet, "/api/remote-approval-proposals?status=awaiting_approval", adminTok, nil); rr.Code != http.StatusOK ||
		!strings.Contains(rr.Body.String(), `"affected_devices":1`) || !strings.Contains(rr.Body.String(), `"site_name"`) {
		t.Fatalf("admin proposal list missing enriched impact/agent fields: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(http.MethodPost, "/api/remote-approval-proposals/"+apiBlockOut.ProposalID+"/approve", adminTok, nil); rr.Code != http.StatusOK {
		t.Fatalf("admin approve agent proposal = %d: %s", rr.Code, rr.Body.String())
	}
	entries, _, err := st.ListAudit(ctx, store.AuditFilter{Action: "remote.approval.update", Target: ag.ID, Limit: 20})
	if err != nil {
		t.Fatalf("list per-device audit: %v", err)
	}
	foundProposalDeviceAudit := false
	for _, e := range entries {
		var d map[string]any
		if err := json.Unmarshal(e.Detail, &d); err == nil && d["proposal_id"] == apiBlockOut.ProposalID && d["bulk"] == true {
			foundProposalDeviceAudit = true
			break
		}
	}
	if !foundProposalDeviceAudit {
		t.Fatalf("missing per-device remote.approval.update audit entry for approved agent proposal %s", apiBlockOut.ProposalID)
	}
	// Non-decider listing completed proposals must not receive decided_by or result.
	if rr := doJSON(http.MethodGet, "/api/remote-approval-proposals?status=completed", devicesOnlyTok, nil); rr.Code != http.StatusOK ||
		strings.Contains(rr.Body.String(), `"decided_by":"admin"`) {
		t.Fatalf("non-decider list leaked decided_by: %d %s", rr.Code, rr.Body.String())
	}
	// Clean up orgViewPropOut.
	_ = doJSON(http.MethodPost, "/api/remote-approval-proposals/"+orgViewPropOut.ProposalID+"/reject", adminTok, nil)

	// Hardening regression 3: narrower-scoped principal cannot weaken ancestor-required approval.
	// Client currently has remote_approval_required=true. Reset site and device to inherit so client decides.
	_ = doJSON(http.MethodPut, "/api/sites/"+site.ID+"/remote-approval", adminTok, map[string]any{"required": nil})
	_ = doJSON(http.MethodPut, "/api/devices/"+ag.ID+"/remote-approval", adminTok, map[string]any{"required": nil})
	siteScopedUser, err := st.CreateUserWithScopes(ctx, "site-appr-"+uuid.NewString()[:6], "hash", models.RoleAdmin,
		[]models.UserScope{{ScopeType: models.ScopeSite, ScopeID: site.ID}})
	if err != nil {
		t.Fatalf("create site-scoped admin: %v", err)
	}
	siteScopedTok := auth.NewToken()
	if err := st.CreateSession(ctx, siteScopedUser.ID, auth.Hash(siteScopedTok), time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("session site-scoped: %v", err)
	}
	// Direct site=false and bulk device=false must both be refused with 403 because client=true is outside siteScopedUser's scope.
	if rr := doJSON(http.MethodPut, "/api/sites/"+site.ID+"/remote-approval", siteScopedTok, map[string]any{"required": false}); rr.Code != http.StatusForbidden {
		t.Fatalf("site-scoped user disabling client-required approval on site = %d, want 403", rr.Code)
	}
	if rr := doJSON(http.MethodPost, "/api/devices/bulk/remote-approval", siteScopedTok, map[string]any{"agent_ids": []string{ag.ID}, "required": false}); rr.Code != http.StatusForbidden {
		t.Fatalf("site-scoped user bulk-disabling client-required approval = %d, want 403", rr.Code)
	}
	// Site-scoped MCP tool cannot even propose weakening client-required approval.
	mcpSiteScopedTC := ai.ToolContext{
		Store:       st,
		Actor:       "mcp:site-appr",
		ScopeUserID: siteScopedUser.ID,
		Channel:     ai.ChannelMCP,
		Permissions: map[string]bool{models.PermDevicesRemoteApproval: true},
	}
	if out := ai.Execute(ctx, mcpSiteScopedTC, "propose_remote_approval", json.RawMessage(`{"scope_type":"site","target_id":"`+site.ID+`","policy":"not_required","reason":"try weaken"}`)).Output; !strings.Contains(out, "ancestor outside your scope") {
		t.Fatalf("site-scoped MCP propose weaken = %s, want ancestor error", out)
	}
	// If an unrestricted admin proposes site=not_required, siteScopedUser cannot approve it (403), leaving it awaiting_approval for admin!
	weakenPropRes := ai.Execute(ctx, mcpAdminTC, "propose_remote_approval", json.RawMessage(`{"scope_type":"site","target_id":"`+site.ID+`","policy":"not_required","reason":"admin proposal"}`))
	var weakenPropOut struct {
		ProposalID string `json:"proposal_id"`
	}
	_ = json.Unmarshal([]byte(weakenPropRes.Output), &weakenPropOut)
	if rr := doJSON(http.MethodPost, "/api/remote-approval-proposals/"+weakenPropOut.ProposalID+"/approve", siteScopedTok, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("site-scoped user approving weaken proposal = %d, want 403", rr.Code)
	}
	if stillWaiting, err := st.GetRemoteApprovalProposal(ctx, weakenPropOut.ProposalID); err != nil || stillWaiting.Status != "awaiting_approval" {
		t.Fatalf("proposal should remain awaiting_approval after scoped 403: err=%v status=%q", err, stillWaiting.Status)
	}
	_ = doJSON(http.MethodPost, "/api/remote-approval-proposals/"+weakenPropOut.ProposalID+"/reject", adminTok, nil)

	// Hardening regression 4: AgentsLosingRemoteApprovalOnMove does not false-positive
	// on same-site move when destGroupID is nil and department requires approval.
	_ = st.SetRemoteApproval(ctx, models.ScopeClient, client.ID, nil)
	_ = st.SetRemoteApproval(ctx, models.ScopeSite, site.ID, nil)
	_ = st.SetRemoteApproval(ctx, models.ScopeGroup, group.ID, boolPtr(true))
	if lowered, err := st.AgentsLosingRemoteApprovalOnMove(ctx, []string{ag.ID}, &site.ID, nil); err != nil || len(lowered) != 0 {
		t.Fatalf("same-site move with nil destGroupID lowered=%v err=%v, want none/nil", lowered, err)
	}
	_ = st.SetRemoteApproval(ctx, models.ScopeGroup, group.ID, nil)

	// Hardening regression 5: target deletion auto-rejects orphaned proposals, and
	// dedupe + per-actor cap (20) does not starve a different proposer.
	tmpGrp, err := st.CreateGroup(ctx, "TempDept-"+uuid.NewString()[:6], &site.ID)
	if err != nil {
		t.Fatalf("create temp group: %v", err)
	}
	orp1, err := st.CreateRemoteApprovalProposal(ctx, &models.RemoteApprovalProposal{
		ScopeType: models.ScopeGroup, TargetID: &tmpGrp.ID, Required: boolPtr(true), Reason: "first", ProposedBy: "ai:actor-a",
	})
	if err != nil {
		t.Fatalf("create orp1: %v", err)
	}
	orp2, err := st.CreateRemoteApprovalProposal(ctx, &models.RemoteApprovalProposal{
		ScopeType: models.ScopeGroup, TargetID: &tmpGrp.ID, Required: boolPtr(false), Reason: "supersede", ProposedBy: "ai:actor-a",
	})
	if err != nil {
		t.Fatalf("create orp2: %v", err)
	}
	if prevOrp, err := st.GetRemoteApprovalProposal(ctx, orp1.ID); err != nil || prevOrp.Status != "rejected" || prevOrp.DecidedBy != "system:superseded" {
		t.Fatalf("earlier duplicate proposal not superseded: err=%v status=%q decided_by=%q", err, prevOrp.Status, prevOrp.DecidedBy)
	}
	if err := st.DeleteGroup(ctx, tmpGrp.ID); err != nil {
		t.Fatalf("delete temp group: %v", err)
	}
	if deadOrp, err := st.GetRemoteApprovalProposal(ctx, orp2.ID); err != nil || deadOrp.Status != "rejected" || deadOrp.DecidedBy != "system:target_deleted" {
		t.Fatalf("orphaned group proposal not auto-rejected: err=%v status=%q decided_by=%q", err, deadOrp.Status, deadOrp.DecidedBy)
	}
	// Fill actor-flood's 20-proposal budget across 20 temporary departments, verify 21st fails
	// with ErrTooManyProposals, and verify actor-other is NOT starved.
	floodGroups := make([]string, 0, store.MaxPendingRemoteApprovalProposalsPerActor+1)
	for i := 0; i < store.MaxPendingRemoteApprovalProposalsPerActor+1; i++ {
		g, err := st.CreateGroup(ctx, "CapDept-"+uuid.NewString()[:8], &site.ID)
		if err != nil {
			t.Fatalf("create cap group %d: %v", i, err)
		}
		floodGroups = append(floodGroups, g.ID)
	}
	for i := 0; i < store.MaxPendingRemoteApprovalProposalsPerActor; i++ {
		gid := floodGroups[i]
		if _, err := st.CreateRemoteApprovalProposal(ctx, &models.RemoteApprovalProposal{
			ScopeType: models.ScopeGroup, TargetID: &gid, Required: boolPtr(true), Reason: "cap", ProposedBy: "ai:actor-flood",
		}); err != nil {
			t.Fatalf("create flood proposal %d: %v", i, err)
		}
	}
	lastGID := floodGroups[store.MaxPendingRemoteApprovalProposalsPerActor]
	if _, err := st.CreateRemoteApprovalProposal(ctx, &models.RemoteApprovalProposal{
		ScopeType: models.ScopeGroup, TargetID: &lastGID, Required: boolPtr(true), Reason: "over-cap", ProposedBy: "ai:actor-flood",
	}); err != store.ErrTooManyProposals {
		t.Fatalf("21st proposal by same actor = %v, want ErrTooManyProposals", err)
	}
	if _, err := st.CreateRemoteApprovalProposal(ctx, &models.RemoteApprovalProposal{
		ScopeType: models.ScopeGroup, TargetID: &lastGID, Required: boolPtr(true), Reason: "other actor ok", ProposedBy: "ai:actor-other",
	}); err != nil {
		t.Fatalf("different actor was starved by actor-flood: %v", err)
	}
	for _, gid := range floodGroups {
		_ = st.DeleteGroup(ctx, gid)
	}

	// Upload, fetch, and delete custom remote chat logo.
	img := image.NewNRGBA(image.Rect(0, 0, 420, 96))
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

	// Stored at up to twice the 200x48 header box: 420x96 becomes 400x91.
	logo, err := png.DecodeConfig(getRec.Body)
	if err != nil || logo.Width != 400 || logo.Height != 91 {
		t.Fatalf("remote logo after upload: %dx%d err=%v", logo.Width, logo.Height, err)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/config/remote-logo", nil)
	delReq.Header.Set("Authorization", "Bearer "+adminTok)
	delRec := httptest.NewRecorder()
	router.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE remote-logo = %d: %s", delRec.Code, delRec.Body.String())
	}

	// The person at the device ends an approved session: the technician's
	// viewer learns why, and the audit records it once.
	if rr := doJSON(http.MethodPut, "/api/devices/"+ag.ID+"/remote-approval", adminTok, map[string]any{"required": true}); rr.Code != http.StatusOK {
		t.Fatalf("require approval = %d: %s", rr.Code, rr.Body.String())
	}
	_, tech2Tok := mkUser(models.RoleTech)
	rr = doJSON(http.MethodPost, "/api/devices/"+ag.ID+"/remote", tech2Tok, map[string]any{"provider": "native", "viewer_key": viewPub})
	var ended models.RemoteSession
	if err := json.Unmarshal(rr.Body.Bytes(), &ended); rr.Code != http.StatusCreated || err != nil || !ended.RequireApproval {
		t.Fatalf("remote start = %d: %s", rr.Code, rr.Body.String())
	}
	agentTicket := ""
	for agentTicket == "" {
		select {
		case raw := <-ch:
			var env protocol.Envelope
			var msg protocol.RemoteStartMsg
			if json.Unmarshal(raw, &env) == nil && env.Type == protocol.MsgRemoteStart && json.Unmarshal(env.Data, &msg) == nil && msg.SessionID == ended.ID {
				agentTicket = msg.AgentTicket
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the agent never got the remote start")
		}
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	relayURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/remote?session=" + ended.ID + "&role="
	viewerDialer := websocket.Dialer{Subprotocols: []string{relaySubprotocol, "rmm-ticket." + ended.ViewerTicket, "rmm-auth." + tech2Tok}}
	viewerWS, _, err := viewerDialer.Dial(relayURL+"viewer", http.Header{"Origin": []string{ts.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer viewerWS.Close()
	agentWS, _, err := websocket.DefaultDialer.Dial(relayURL+"agent", http.Header{"Authorization": []string{"Remote-Agent " + agentTicket}})
	if err != nil {
		t.Fatal(err)
	}
	defer agentWS.Close()
	if err := agentWS.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(models.RemoteCloseEndedByUser, "ended_by_user"), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	_ = viewerWS.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := viewerWS.ReadMessage(); !websocket.IsCloseError(err, models.RemoteCloseEndedByUser) {
		t.Fatalf("the viewer got %v, want close code %d", err, models.RemoteCloseEndedByUser)
	}
	entries = nil
	for deadline := time.Now().Add(5 * time.Second); len(entries) == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if entries, _, err = st.ListAudit(ctx, store.AuditFilter{Action: "remote.ended_by_user", Target: ag.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if len(entries) != 1 || !strings.Contains(string(entries[0].Detail), ended.ID) {
		t.Fatalf("audit entries for the ended session = %+v, want one naming it", entries)
	}
}

func boolPtr(v bool) *bool { return &v }

// A restricted user holding devices.remote.approval may exempt what they
// control, but not from a requirement set above their scope: neither by first
// setting a level of their own, nor by moving devices to an exempt place.
func TestRestrictedUserCannotDropAncestorApprovalPostgres(t *testing.T) {
	dbURL := os.Getenv("RMM_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("RMM_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	st := newTestStore(t, dbURL)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.Migrate(ctx))
	h := hub.New()
	cfg := &config.Config{APIRateLimit: 100000, RemoteE2EPolicy: "preferred"}
	router := New(cfg, st, h, jobs.New(st, h), remote.NewManager(st, h, "", "", "", false, false), remote.NewRelay(),
		ai.NewEngine(ai.NewClient("", "", ""), st, nil, nil, cfg), nil, nil).Router()

	suffix := uuid.NewString()[:8]
	client, err := st.CreateClient(ctx, "Requires "+suffix)
	must(err)
	site, err := st.CreateSite(ctx, client.ID, "Main")
	must(err)
	dept, err := st.CreateGroup(ctx, "Finance", &site.ID)
	must(err)
	exempt, err := st.CreateGroup(ctx, "Kiosks", &site.ID)
	must(err)
	otherClient, err := st.CreateClient(ctx, "Open "+suffix)
	must(err)
	otherSite, err := st.CreateSite(ctx, otherClient.ID, "Open site")
	must(err)
	ag, err := st.CreateAgent(ctx, "PC-"+suffix, "windows", "amd64", "0.15.0", "tok-"+suffix, &site.ID, &dept.ID)
	must(err)
	_, err = st.CreateAgent(ctx, "KIOSK-"+suffix, "windows", "amd64", "0.15.0", "tok-k-"+suffix, &site.ID, &exempt.ID)
	must(err)

	login := func(scopes ...models.UserScope) string {
		t.Helper()
		u, err := st.CreateUserWithScopes(ctx, "anc-"+uuid.NewString()[:8], "hash", models.RoleAdmin, scopes)
		must(err)
		tok := auth.NewToken()
		must(st.CreateSession(ctx, u.ID, auth.Hash(tok), time.Now().Add(time.Hour)))
		return tok
	}
	admin := login()
	siteUser := login(models.UserScope{ScopeType: models.ScopeSite, ScopeID: site.ID}, models.UserScope{ScopeType: models.ScopeSite, ScopeID: otherSite.ID})
	clientUser := login(models.UserScope{ScopeType: models.ScopeClient, ScopeID: client.ID}, models.UserScope{ScopeType: models.ScopeClient, ScopeID: otherClient.ID})

	call := func(want int, method, path, tok string, payload any) string {
		t.Helper()
		b, err := json.Marshal(payload)
		must(err)
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s %v = %d %s, want %d", method, path, payload, rec.Code, rec.Body.String(), want)
		}
		return rec.Body.String()
	}
	set := func(want int, tok, level, id string, required any) string {
		t.Helper()
		return call(want, http.MethodPut, "/api/"+level+"/"+id+"/remote-approval", tok, map[string]any{"required": required})
	}
	bulkOff := func(want int, tok string) {
		t.Helper()
		call(want, http.MethodPost, "/api/devices/bulk/remote-approval", tok, map[string]any{"agent_ids": []string{ag.ID}, "required": false})
	}
	// Three ways out of the requirement by re-filing the device, each checked
	// where it left the device before putting it back.
	refile := func(want int, tok string) {
		t.Helper()
		deref := func(id *string) string {
			if id == nil {
				return ""
			}
			return *id
		}
		for _, m := range []struct {
			method, path string
			body         map[string]any
			site, dept   string
		}{
			{http.MethodPatch, "/api/devices/" + ag.ID + "/group", map[string]any{"group_id": exempt.ID}, site.ID, exempt.ID},
			{http.MethodPatch, "/api/devices/" + ag.ID + "/site", map[string]any{"site_id": otherSite.ID}, otherSite.ID, ""},
			{http.MethodPost, "/api/devices/bulk/move", map[string]any{"agent_ids": []string{ag.ID}, "site_id": otherSite.ID}, otherSite.ID, ""},
		} {
			call(want, m.method, m.path, tok, m.body)
			got, err := st.GetAgent(ctx, ag.ID)
			must(err)
			wantSite, wantDept, wantRequired := m.site, m.dept, false
			if want != http.StatusOK { // refused: nothing moved
				wantSite, wantDept, wantRequired = site.ID, dept.ID, true
			}
			if deref(got.SiteID) != wantSite || deref(got.GroupID) != wantDept || got.EffectiveRemoteApproval != wantRequired {
				t.Fatalf("after %s = %d: site %s dept %q required %v, want %s %q %v", m.path, want,
					deref(got.SiteID), deref(got.GroupID), got.EffectiveRemoteApproval, wantSite, wantDept, wantRequired)
			}
			must(st.SetAgentSite(ctx, ag.ID, &site.ID))
			must(st.SetAgentGroup(ctx, ag.ID, &dept.ID))
		}
	}
	on, off := true, false
	reset := func(clientValue, siteValue *bool) {
		t.Helper()
		must(st.SetRemoteApproval(ctx, models.ScopeClient, client.ID, clientValue))
		must(st.SetRemoteApproval(ctx, models.ScopeSite, site.ID, siteValue))
		must(st.SetRemoteApproval(ctx, models.ScopeGroup, dept.ID, nil))
		must(st.SetRemoteApproval(ctx, models.ScopeGroup, exempt.ID, &off))
		must(st.SetRemoteApproval(ctx, models.ScopeAgent, ag.ID, nil))
	}
	requires := func(want bool) {
		t.Helper()
		got, err := st.GetAgent(ctx, ag.ID)
		must(err)
		if got.EffectiveRemoteApproval != want {
			t.Fatalf("effective approval = %v (from %s), want %v", got.EffectiveRemoteApproval, got.RemoteApprovalSource, want)
		}
	}

	// The client requires approval and is outside siteUser's scope.
	reset(&on, nil)
	set(http.StatusOK, siteUser, "sites", site.ID, true)
	set(http.StatusForbidden, siteUser, "groups", dept.ID, false)
	set(http.StatusForbidden, siteUser, "devices", ag.ID, false)
	bulkOff(http.StatusForbidden, siteUser)
	set(http.StatusOK, siteUser, "groups", dept.ID, true)
	set(http.StatusForbidden, siteUser, "devices", ag.ID, false)
	refile(http.StatusForbidden, siteUser)
	requires(true)

	// Security regression (B1 Method A): setting a device-level TRUE override
	// before moving the device into an exempt department or another site must
	// still be refused so a restricted user cannot pivot and clear the device
	// override afterward.
	reset(&on, nil)
	set(http.StatusOK, siteUser, "devices", ag.ID, true)
	call(http.StatusForbidden, http.MethodPatch, "/api/devices/"+ag.ID+"/group", siteUser, map[string]any{"group_id": exempt.ID})
	call(http.StatusForbidden, http.MethodPatch, "/api/devices/"+ag.ID+"/site", siteUser, map[string]any{"site_id": otherSite.ID})
	call(http.StatusForbidden, http.MethodPost, "/api/devices/bulk/move", siteUser, map[string]any{"agent_ids": []string{ag.ID}, "site_id": otherSite.ID})
	call(http.StatusForbidden, http.MethodPost, "/api/devices/bulk/move", siteUser, map[string]any{"agent_ids": []string{ag.ID}, "site_id": site.ID, "group_id": exempt.ID})
	requires(true)

	// Security regression (B1 Method B): setting an in-scope destination site
	// to TRUE before moving the device out from under an out-of-scope TRUE
	// client must also be refused so siteUser cannot launder control and clear
	// otherSite afterward.
	reset(&on, nil)
	set(http.StatusOK, siteUser, "sites", otherSite.ID, true)
	call(http.StatusForbidden, http.MethodPatch, "/api/devices/"+ag.ID+"/site", siteUser, map[string]any{"site_id": otherSite.ID})
	call(http.StatusForbidden, http.MethodPost, "/api/devices/bulk/move", siteUser, map[string]any{"agent_ids": []string{ag.ID}, "site_id": otherSite.ID})
	set(http.StatusOK, siteUser, "sites", otherSite.ID, nil)
	requires(true)

	// Legitimate control for B1: moving a device to another non-exempt
	// department in the same site stays governed by the out-of-scope client
	// requirement and must succeed.
	otherDept, err := st.CreateGroup(ctx, "Operations", &site.ID)
	must(err)
	call(http.StatusOK, http.MethodPatch, "/api/devices/"+ag.ID+"/group", siteUser, map[string]any{"group_id": otherDept.ID})
	requires(true)
	must(st.SetAgentGroup(ctx, ag.ID, &dept.ID))

	// Security regression (B5): resetting an exempt site back to Inherit (null)
	// under a client requiring approval reports lower_level_off for exempt
	// devices below it, and proposals targeting that site report
	// ancestor_required=true.
	reset(&on, &off)
	inheritBody := set(http.StatusOK, admin, "sites", site.ID, nil)
	var inheritOut struct {
		LowerLevelOff *int `json:"lower_level_off"`
	}
	must(json.Unmarshal([]byte(inheritBody), &inheritOut))
	if inheritOut.LowerLevelOff == nil || *inheritOut.LowerLevelOff != 1 {
		t.Fatalf("site inherit under client=true = %s, want lower_level_off=1", inheritBody)
	}
	inheritProp, err := st.CreateRemoteApprovalProposal(ctx, &models.RemoteApprovalProposal{
		ScopeType:  models.ScopeSite,
		TargetID:   &site.ID,
		Required:   nil,
		Reason:     "Restore client inheritance",
		ProposedBy: "mcp:test-b5",
	})
	must(err)
	propListBody := call(http.StatusOK, http.MethodGet, "/api/remote-approval-proposals?status=awaiting_approval", admin, nil)
	var propList struct {
		Proposals []models.RemoteApprovalProposal `json:"proposals"`
	}
	must(json.Unmarshal([]byte(propListBody), &propList))
	foundInherit := false
	for _, p := range propList.Proposals {
		if p.ID == inheritProp.ID {
			foundInherit = true
			if !p.AncestorRequired || p.LowerLevelOff != 1 {
				t.Fatalf("inherit proposal = %+v, want ancestor_required=true and lower_level_off=1", p)
			}
		}
	}
	if !foundInherit {
		t.Fatalf("inherit proposal %s not returned", inheritProp.ID)
	}
	call(http.StatusOK, http.MethodPost, "/api/remote-approval-proposals/"+inheritProp.ID+"/reject", admin, nil)

	// Security regression (B2): two distinct static API tokens receive distinct
	// proposal actors so they neither supersede each other's pending proposals
	// nor share the per-actor 20-proposal cap.
	tokARaw := auth.NewToken()
	tokBRaw := auth.NewToken()
	tokAID, err := st.CreateAPIToken(ctx, auth.Hash(tokARaw), "mcp-token-a-"+suffix, models.RoleAdmin, nil, nil)
	must(err)
	tokBID, err := st.CreateAPIToken(ctx, auth.Hash(tokBRaw), "mcp-token-b-"+suffix, models.RoleAdmin, nil, nil)
	must(err)
	srv := New(cfg, st, h, jobs.New(st, h), remote.NewManager(st, h, "", "", "", false, false), remote.NewRelay(),
		ai.NewEngine(ai.NewClient("", "", ""), st, nil, nil, cfg), nil, nil)
	idA, err := srv.authenticateToken(ctx, "/mcp", tokARaw)
	must(err)
	idB, err := srv.authenticateToken(ctx, "/mcp", tokBRaw)
	must(err)
	if idA.actor != "api" || idB.actor != "api" {
		t.Fatalf("static API tokens must keep actor=api for REST human gates: got %q, %q", idA.actor, idB.actor)
	}
	if idA.proposalActor != "api:"+tokAID || idB.proposalActor != "api:"+tokBID || idA.proposalActor == idB.proposalActor {
		t.Fatalf("static API tokens did not get distinct proposalActor values: %q vs %q", idA.proposalActor, idB.proposalActor)
	}
	propA, err := st.CreateRemoteApprovalProposal(ctx, &models.RemoteApprovalProposal{
		ScopeType:  models.ScopeSite,
		TargetID:   &site.ID,
		Required:   &on,
		Reason:     "Token A proposal",
		ProposedBy: "mcp:" + idA.proposalActor,
	})
	must(err)
	propB, err := st.CreateRemoteApprovalProposal(ctx, &models.RemoteApprovalProposal{
		ScopeType:  models.ScopeSite,
		TargetID:   &site.ID,
		Required:   &on,
		Reason:     "Token B proposal",
		ProposedBy: "mcp:" + idB.proposalActor,
	})
	must(err)
	gotA, err := st.GetRemoteApprovalProposal(ctx, propA.ID)
	must(err)
	if gotA.Status != "awaiting_approval" {
		t.Fatalf("token B superseded token A's proposal: status=%q", gotA.Status)
	}
	call(http.StatusOK, http.MethodPost, "/api/remote-approval-proposals/"+propA.ID+"/reject", admin, nil)
	call(http.StatusOK, http.MethodPost, "/api/remote-approval-proposals/"+propB.ID+"/reject", admin, nil)

	// Someone above already exempted the site: what is below it may follow.
	reset(&on, &off)
	set(http.StatusOK, siteUser, "groups", dept.ID, false)
	bulkOff(http.StatusOK, siteUser)
	requires(false)
	if got, err := st.GetAgent(ctx, ag.ID); err != nil || got.RemoteApprovalRequired == nil || *got.RemoteApprovalRequired {
		t.Fatalf("bulk exemption was not stored on the device: %+v err=%v", got, err)
	}

	// Someone above already exempted the device: setting the same value again
	// takes nothing away.
	reset(&on, &on)
	must(st.SetRemoteApproval(ctx, models.ScopeAgent, ag.ID, &off))
	set(http.StatusOK, siteUser, "devices", ag.ID, false)
	bulkOff(http.StatusOK, siteUser)
	requires(false)

	// The requirement is siteUser's own.
	reset(nil, &on)
	refile(http.StatusOK, siteUser)
	set(http.StatusOK, siteUser, "groups", dept.ID, false)
	requires(false)

	// clientUser controls the client that requires it.
	reset(&on, &on)
	refile(http.StatusOK, clientUser)
	set(http.StatusOK, clientUser, "devices", ag.ID, false)
	requires(false)

	// Requiring approval on the client says how many devices stay exempt. A
	// device that requires it by itself inside an exempt department does not.
	oneExempt := func(level, id string) {
		t.Helper()
		body := set(http.StatusOK, admin, level, id, true)
		var out struct {
			LowerLevelOff *int `json:"lower_level_off"`
		}
		must(json.Unmarshal([]byte(body), &out))
		if out.LowerLevelOff == nil || *out.LowerLevelOff != 1 {
			t.Fatalf("%s required = %s, want one exempt device", level, body)
		}
	}
	reset(nil, nil)
	oneExempt("clients", client.ID)
	must(st.SetAgentGroup(ctx, ag.ID, &exempt.ID))
	must(st.SetRemoteApproval(ctx, models.ScopeAgent, ag.ID, &on))
	oneExempt("sites", site.ID)

	// An empty site means the same as none.
	call(http.StatusOK, http.MethodPatch, "/api/devices/"+ag.ID+"/site", admin, map[string]any{"site_id": ""})
	if got, err := st.GetAgent(ctx, ag.ID); err != nil || got.SiteID != nil {
		t.Fatalf("device still filed after an empty site: %+v err=%v", got, err)
	}
}
