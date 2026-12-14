package store

import "testing"

func TestEscapeLikeAndLikePattern(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "%%"},
		{"  disk  ", "%disk%"},
		{"100%", `%100\%%`},
		{"web_01", `%web\_01%`},
		{`C:\temp\a_b%c`, `%C:\\temp\\a\_b\%c%`},
		{"%%__", `%\%\%\_\_%`},
	}
	for _, tc := range cases {
		if got := likePattern(tc.in); got != tc.want {
			t.Errorf("likePattern(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
