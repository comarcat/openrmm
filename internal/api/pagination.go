package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/p1ngu/rmm/internal/store"
)

type listQueryParams struct {
	Q             string
	Limit         int
	Offset        int
	HasPagination bool
}

// parseListQuery validates the optional ?q=, ?limit=, and ?offset= parameters
// shared by the list endpoints. defaultLimit is used when ?limit= is omitted
// (0 means return every matching row for backward compatibility with existing
// API consumers and pickers).
func parseListQuery(r *http.Request, defaultLimit int) (listQueryParams, string) {
	query := r.URL.Query()
	out := listQueryParams{
		Q:             strings.TrimSpace(query.Get("q")),
		Limit:         defaultLimit,
		HasPagination: defaultLimit > 0,
	}
	if !utf8.ValidString(out.Q) || strings.ContainsRune(out.Q, 0) {
		return listQueryParams{}, "q contains invalid characters"
	}
	if utf8.RuneCountInString(out.Q) > store.MaxSearchQueryLen {
		return listQueryParams{}, fmt.Sprintf("q must be at most %d characters", store.MaxSearchQueryLen)
	}
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > store.MaxListLimit {
			return listQueryParams{}, fmt.Sprintf("limit must be between 1 and %d", store.MaxListLimit)
		}
		out.Limit = n
		out.HasPagination = true
	}
	if raw := strings.TrimSpace(query.Get("offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > store.MaxListOffset {
			return listQueryParams{}, fmt.Sprintf("offset must be between 0 and %d", store.MaxListOffset)
		}
		out.Offset = n
		out.HasPagination = true
	}
	return out, ""
}

// slicePage applies optional limit/offset pagination to an already scope- and
// search-filtered slice, returning a non-nil page slice and the pre-slice total.
func slicePage[T any](items []T, limit, offset int) ([]T, int) {
	total := len(items)
	if total == 0 {
		return []T{}, 0
	}
	start := offset
	if start < 0 {
		start = 0
	}
	if start >= total {
		return []T{}, total
	}
	if limit <= 0 {
		return items[start:], total
	}
	end := start + limit
	if end > total {
		end = total
	}
	return items[start:end], total
}

func anyContainsFold(needle string, fields ...string) bool {
	if needle == "" {
		return true
	}
	low := strings.ToLower(needle)
	for _, f := range fields {
		if f != "" && strings.Contains(strings.ToLower(f), low) {
			return true
		}
	}
	return false
}
