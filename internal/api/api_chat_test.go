package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/auth"
	"github.com/p1ngu/rmm/internal/models"
)

func TestNormalizeChatTitle(t *testing.T) {
	got, err := normalizeChatTitle("  Patch window  ")
	if err != nil || got != "Patch window" {
		t.Fatalf("normalizeChatTitle = (%q, %v), want (%q, nil)", got, err, "Patch window")
	}
	exact := strings.Repeat("é", maxChatTitleLength)
	if got, err := normalizeChatTitle(exact); err != nil || got != exact {
		t.Fatalf("exact limit rejected: (%d runes, %v)", len([]rune(got)), err)
	}
	for _, bad := range []string{"", "   \t\n", "a\x00b", strings.Repeat("a", maxChatTitleLength+1)} {
		if _, err := normalizeChatTitle(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestCreateChatSessionTitle(t *testing.T) {
	f := newUsersFixture(t)
	const path = "/api/chat/sessions"
	limit := strings.Repeat("🌍", 120)
	for _, tc := range []struct{ body, want string }{
		{"", "New chat"},
		{`{}`, "New chat"},
		{`{"title":""}`, "New chat"},
		{`{"title":"  "}`, "New chat"},
		{`{"title":"  ` + limit + `  "}`, limit},
	} {
		rec := f.do(http.MethodPost, path, tc.body)
		var got models.ChatSession
		if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Title != tc.want {
			t.Errorf("create with %.30q: status %d, title %.30q, want %.30q", tc.body, rec.Code, got.Title, tc.want)
		}
	}
	for _, body := range []string{`{"title":"` + limit + `x"}`, `{"title":"a\u0000b"}`, `{"title":42}`, `{"title":`} {
		if rec := f.do(http.MethodPost, path, body); rec.Code != http.StatusBadRequest {
			t.Errorf("create with %.30q: status %d, want 400", body, rec.Code)
		}
	}
}

func TestUpdateChatSession(t *testing.T) {
	f := newUsersFixture(t)
	ctx := context.Background()

	otherToken := auth.NewToken()
	if err := f.store.CreateSession(ctx, f.target.ID, auth.Hash(otherToken), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	doAs := func(tok, method, target, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		return rec
	}
	create := func(tok, title string) models.ChatSession {
		t.Helper()
		rec := doAs(tok, http.MethodPost, "/api/chat/sessions", `{"title":"`+title+`"}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create chat status=%d body=%s", rec.Code, rec.Body.String())
		}
		var s models.ChatSession
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	listIDs := func(tok string) []string {
		t.Helper()
		rec := doAs(tok, http.MethodGet, "/api/chat/sessions", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("list chats status=%d body=%s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Sessions []models.ChatSession `json:"sessions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		ids := make([]string, len(resp.Sessions))
		for i, s := range resp.Sessions {
			ids[i] = s.ID
		}
		return ids
	}

	first := create(f.token, "First")
	time.Sleep(2 * time.Millisecond)
	second := create(f.token, "Second")
	time.Sleep(2 * time.Millisecond)
	third := create(f.token, "")

	// Conversations belong to the user's id. Fail when the conversation is not in
	// the list, or a wrong owner would make every title check below pass.
	titleOf := func(id string) string {
		t.Helper()
		sessions, err := f.store.ListChatSessions(ctx, f.admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sessions {
			if s.ID == id {
				return s.Title
			}
		}
		t.Fatalf("conversation %s is not in its owner's list", id)
		return ""
	}

	// A message names a conversation that still has the placeholder title.
	if err := f.store.MaybeTitleChatSession(ctx, third.ID, "Auto title"); err != nil {
		t.Fatal(err)
	}
	if got := titleOf(third.ID); got != "Auto title" {
		t.Fatalf("placeholder title after a message = %q, want %q", got, "Auto title")
	}

	// Rename trims whitespace.
	rec := f.do(http.MethodPatch, "/api/chat/sessions/"+third.ID, `{"title":"  Weekly audit  "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename status=%d body=%s", rec.Code, rec.Body.String())
	}
	var updated models.ChatSession
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Title != "Weekly audit" || updated.PinnedAt != nil {
		t.Fatalf("unexpected updated session: %+v", updated)
	}

	// Later messages keep a title the owner typed, even one that reads like the
	// placeholder.
	for _, title := range []string{"New chat", "New conversation", "Weekly audit"} {
		if r := f.do(http.MethodPatch, "/api/chat/sessions/"+third.ID, `{"title":"`+title+`"}`); r.Code != http.StatusOK {
			t.Fatalf("rename to %q status=%d body=%s", title, r.Code, r.Body.String())
		}
		if err := f.store.MaybeTitleChatSession(ctx, third.ID, "Second auto title"); err != nil {
			t.Fatal(err)
		}
		if got := titleOf(third.ID); got != title {
			t.Errorf("title after renaming to %q and a message = %q", title, got)
		}
	}

	// Validation failures.
	for _, body := range []string{`{}`, `{"title":"   "}`, `{"title":"a\u0000b"}`, `{"title":"` + strings.Repeat("x", maxChatTitleLength+1) + `"}`} {
		if r := f.do(http.MethodPatch, "/api/chat/sessions/"+first.ID, body); r.Code != http.StatusBadRequest {
			t.Errorf("body %s: status=%d, want 400", body, r.Code)
		}
	}

	// Pinning moves older sessions ahead of newer unpinned ones; re-pinning keeps pinned_at.
	rec = f.do(http.MethodPatch, "/api/chat/sessions/"+first.ID, `{"pinned":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("pin first status=%d body=%s", rec.Code, rec.Body.String())
	}
	var pinnedFirst models.ChatSession
	if err := json.Unmarshal(rec.Body.Bytes(), &pinnedFirst); err != nil {
		t.Fatal(err)
	}
	if pinnedFirst.PinnedAt == nil {
		t.Fatal("expected pinned_at to be set")
	}
	time.Sleep(2 * time.Millisecond)
	rec = f.do(http.MethodPatch, "/api/chat/sessions/"+first.ID, `{"pinned":true}`)
	var repinned models.ChatSession
	if err := json.Unmarshal(rec.Body.Bytes(), &repinned); err != nil {
		t.Fatal(err)
	}
	if repinned.PinnedAt == nil || !repinned.PinnedAt.Equal(*pinnedFirst.PinnedAt) {
		t.Fatalf("re-pin changed pinned_at: %v -> %v", pinnedFirst.PinnedAt, repinned.PinnedAt)
	}

	time.Sleep(2 * time.Millisecond)
	if r := f.do(http.MethodPatch, "/api/chat/sessions/"+second.ID, `{"pinned":true,"title":"Second pinned"}`); r.Code != http.StatusOK {
		t.Fatalf("pin+rename second status=%d body=%s", r.Code, r.Body.String())
	}
	got := listIDs(f.token)
	want := []string{second.ID, first.ID, third.ID}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("pinned order = %v, want %v", got, want)
	}

	// Unpinning restores newest-first ordering among unpinned conversations.
	if r := f.do(http.MethodPatch, "/api/chat/sessions/"+second.ID, `{"pinned":false}`); r.Code != http.StatusOK {
		t.Fatalf("unpin second status=%d body=%s", r.Code, r.Body.String())
	}
	got = listIDs(f.token)
	want = []string{first.ID, third.ID, second.ID}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("after unpin order = %v, want %v", got, want)
	}

	// Ownership and missing session checks.
	if r := doAs(otherToken, http.MethodPatch, "/api/chat/sessions/"+first.ID, `{"title":"Hijacked"}`); r.Code != http.StatusForbidden {
		t.Errorf("other user rename status=%d, want 403", r.Code)
	}
	if r := doAs(otherToken, http.MethodPatch, "/api/chat/sessions/"+first.ID, `{"pinned":false}`); r.Code != http.StatusForbidden {
		t.Errorf("other user unpin status=%d, want 403", r.Code)
	}
	if r := f.do(http.MethodPatch, "/api/chat/sessions/"+uuid.NewString(), `{"pinned":true}`); r.Code != http.StatusNotFound {
		t.Errorf("missing session status=%d, want 404", r.Code)
	}
}
