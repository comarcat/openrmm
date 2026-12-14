package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/p1ngu/rmm/internal/store"
)

func TestParseListQuery(t *testing.T) {
	req := func(rawQuery string) *http.Request {
		return httptest.NewRequest(http.MethodGet, "/api/test?"+rawQuery, nil)
	}

	// Omitted parameters with defaultLimit=0 keep full-list behavior.
	p, errMsg := parseListQuery(req(""), 0)
	if errMsg != "" || p.Q != "" || p.Limit != 0 || p.Offset != 0 || p.HasPagination {
		t.Fatalf("empty default 0 = %+v err=%q", p, errMsg)
	}

	// Omitted parameters with defaultLimit=100 apply the default page size.
	p, errMsg = parseListQuery(req(""), store.DefaultJobListLimit)
	if errMsg != "" || p.Limit != 100 || p.Offset != 0 || !p.HasPagination {
		t.Fatalf("empty default 100 = %+v err=%q", p, errMsg)
	}

	// Valid query, limit and offset (including exact boundary values).
	q200 := strings.Repeat("é", store.MaxSearchQueryLen)
	v := url.Values{"q": {"  " + q200 + "  "}, "limit": {"500"}, "offset": {"1000000"}}
	p, errMsg = parseListQuery(req(v.Encode()), 0)
	if errMsg != "" || p.Q != q200 || p.Limit != 500 || p.Offset != 1_000_000 || !p.HasPagination {
		t.Fatalf("valid boundary = %+v err=%q", p, errMsg)
	}

	// Offset alone marks HasPagination without forcing a limit.
	p, errMsg = parseListQuery(req("offset=10"), 0)
	if errMsg != "" || p.Limit != 0 || p.Offset != 10 || !p.HasPagination {
		t.Fatalf("offset only = %+v err=%q", p, errMsg)
	}

	// Invalid queries fail closed with clear messages.
	bad := []struct {
		query string
		want  string
	}{
		{"q=" + url.QueryEscape(strings.Repeat("a", store.MaxSearchQueryLen+1)), "200"},
		{"q=" + url.QueryEscape(strings.Repeat("é", store.MaxSearchQueryLen+1)), "200"},
		{"q=foo%00bar", "invalid"},
		{"q=%ff", "invalid"},
		{"limit=0", "limit"},
		{"limit=-1", "limit"},
		{"limit=501", "limit"},
		{"limit=abc", "limit"},
		{"offset=-1", "offset"},
		{"offset=1000001", "offset"},
		{"offset=xyz", "offset"},
	}
	for _, tc := range bad {
		if _, msg := parseListQuery(req(tc.query), 100); !strings.Contains(msg, tc.want) {
			t.Errorf("parseListQuery(%q) err=%q, want substring %q", tc.query, msg, tc.want)
		}
	}
}

func TestSlicePage(t *testing.T) {
	empty, total := slicePage([]int(nil), 50, 0)
	if empty == nil || len(empty) != 0 || total != 0 {
		t.Fatalf("nil slice = (%#v, %d), want non-nil empty and 0", empty, total)
	}

	items := []int{1, 2, 3, 4, 5}
	got, total := slicePage(items, 0, 0)
	if total != 5 || len(got) != 5 {
		t.Fatalf("unbounded = (%v, %d)", got, total)
	}
	got, total = slicePage(items, 2, 0)
	if total != 5 || len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("page 1 = (%v, %d)", got, total)
	}
	got, total = slicePage(items, 2, 4)
	if total != 5 || len(got) != 1 || got[0] != 5 {
		t.Fatalf("tail page = (%v, %d)", got, total)
	}
	got, total = slicePage(items, 2, 5)
	if got == nil || len(got) != 0 || total != 5 {
		t.Fatalf("past end = (%#v, %d)", got, total)
	}
	got, total = slicePage(items, 0, 3)
	if total != 5 || len(got) != 2 || got[0] != 4 || got[1] != 5 {
		t.Fatalf("offset without limit = (%v, %d)", got, total)
	}
	got, total = slicePage(items, 2, -5)
	if total != 5 || len(got) != 2 || got[0] != 1 {
		t.Fatalf("negative offset clamped = (%v, %d)", got, total)
	}
}

func TestAnyContainsFold(t *testing.T) {
	if !anyContainsFold("", "abc") {
		t.Fatal("empty needle must match")
	}
	if !anyContainsFold("DISK", "", "Check Disk Space") {
		t.Fatal("case-insensitive match expected")
	}
	if anyContainsFold("missing", "alpha", "beta") {
		t.Fatal("unexpected match")
	}
}
