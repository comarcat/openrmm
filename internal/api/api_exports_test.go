package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/p1ngu/rmm/internal/config"
	"github.com/p1ngu/rmm/internal/exports"
)

// An export link works for whoever asked for it and for nobody else. API tokens
// all act as "api", so the link has to name the token.
func TestExportLinkBelongsToItsCaller(t *testing.T) {
	cfg := &config.Config{AdminToken: "synthetic-admin-token-for-export-links"}
	s := &Server{cfg: cfg}
	download := func(mintedFor, actor, proposalActor string) int {
		t.Helper()
		// An unknown kind is refused after the ownership checks, with 400.
		token, err := exports.Mint(cfg, exports.Claims{Kind: "none", User: mintedFor})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "/api/exports?token="+url.QueryEscape(token), nil)
		ctx := context.WithValue(r.Context(), actorKey, actor)
		ctx = context.WithValue(ctx, proposalActorKey, proposalActor)
		w := httptest.NewRecorder()
		s.exportCSV(w, r.WithContext(ctx))
		return w.Code
	}
	for name, tc := range map[string]struct {
		mintedFor, actor, proposalActor string
		want                            int
	}{
		"the API token that asked": {"api:token-a", "api", "api:token-a", http.StatusBadRequest},
		"another API token":        {"api:token-a", "api", "api:token-b", http.StatusForbidden},
		"the user who asked":       {"user-a", "user-a", "user-a", http.StatusBadRequest},
		"another user":             {"user-a", "user-b", "user-b", http.StatusForbidden},
	} {
		if got := download(tc.mintedFor, tc.actor, tc.proposalActor); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}
