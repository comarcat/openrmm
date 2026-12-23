package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/store"
)

// historyCategoryPermission is what a person needs, besides seeing the device,
// to see each part of its history: the permission that already guards the
// record it comes from. A category they lack is left out, not refused. Remote
// sessions are only in the audit log. Updates and Device also have entries from
// it, which getDeviceHistory leaves out for whoever may not read that log.
var historyCategoryPermission = map[string]string{
	store.HistoryUpdates:    models.PermPatchesView,
	store.HistoryScripts:    models.PermJobsView,
	store.HistoryTasks:      models.PermJobsView,
	store.HistoryAlerts:     models.PermAlertsView,
	store.HistoryRemote:     models.PermAuditView,
	store.HistoryDevice:     models.PermDevicesView,
	store.HistoryConnection: models.PermDevicesView,
}

// allowedHistoryCategories are the categories this request may read.
func allowedHistoryCategories(r *http.Request, audit bool) []string {
	var out []string
	for _, c := range store.HistoryCategories {
		if c == store.HistoryRemote && !audit {
			continue
		}
		if hasPermission(r, historyCategoryPermission[c]) {
			out = append(out, c)
		}
	}
	return out
}

// getDeviceHistory serves GET /api/devices/{id}/history: one page of what the
// device has done, newest first.
//
//	categories  comma-separated subset of the allowed categories (default: all
//	            allowed except connection)
//	problems    "1" for failures and alerts raised only
//	cursor      the previous page's next_cursor; the page continues after it
//	limit       page size, 1–200 (default 50)
func (s *Server) getDeviceHistory(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !s.requireAgent(w, r, id) {
		return
	}
	scope := s.scopeUserID(r)
	// As in listAudit, even an admin with user scopes cannot read the log.
	audit := scope == "" && hasPermission(r, models.PermAuditView)
	allowed := allowedHistoryCategories(r, audit)
	q := store.DeviceHistoryQuery{AgentID: id, Categories: map[string]bool{}, ProblemsOnly: r.URL.Query().Get("problems") == "1",
		ScopeUserID: scope, Audit: audit}
	if raw := strings.TrimSpace(r.URL.Query().Get("categories")); raw != "" {
		want := map[string]bool{}
		for _, c := range strings.Split(raw, ",") {
			want[strings.TrimSpace(c)] = true
		}
		for _, c := range allowed {
			if want[c] {
				q.Categories[c] = true
			}
		}
	} else {
		for _, c := range allowed {
			if c != store.HistoryConnection {
				q.Categories[c] = true
			}
		}
	}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		at, entryID, ok := strings.Cut(raw, "|")
		t, err := time.Parse(time.RFC3339Nano, at)
		if !ok || err != nil || entryID == "" || len(entryID) > 64 || !utf8.ValidString(entryID) || strings.ContainsRune(entryID, 0) {
			writeErr(w, http.StatusBadRequest, "invalid cursor")
			return
		}
		q.Before, q.BeforeID = t, entryID
	}
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			writeErr(w, http.StatusBadRequest, "limit must be between 1 and 200")
			return
		}
		q.Limit = n
	}
	items, more, err := s.store.DeviceHistory(r.Context(), q)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unable to read device history")
		return
	}
	if items == nil {
		items = []store.DeviceHistoryItem{}
	}
	resp := map[string]any{"items": items, "has_more": more, "categories": allowed}
	if more && len(items) > 0 {
		last := items[len(items)-1]
		resp["next_cursor"] = last.At.Format(time.RFC3339Nano) + "|" + last.ID
	}
	writeJSON(w, http.StatusOK, resp)
}
