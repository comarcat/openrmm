package main

import "testing"

func TestConsoleSessionUser(t *testing.T) {
	if got := consoleSessionUser(2, 2, "ana"); got != "2:ana" {
		t.Errorf("session on the screen = %q, want 2:ana", got)
	}
	// Switched away, handed to Remote Desktop, no session on the screen, and
	// nobody signed in.
	for _, tc := range []struct {
		own, console uint32
		account      string
	}{{2, 3, "ana"}, {2, 1, "ana"}, {2, 0xFFFFFFFF, "ana"}, {2, 2, ""}} {
		if got := consoleSessionUser(tc.own, tc.console, tc.account); got != "" {
			t.Errorf("%+v = %q, want none", tc, got)
		}
	}
	// The same session with another person signed in is not the same approver.
	if consoleSessionUser(2, 2, "ana") == consoleSessionUser(2, 2, "bruno") {
		t.Error("two people in one session look the same")
	}
	// A locked workstation or non-Default desktop (Winlogon) must never count
	// as the active approver.
	if got := consoleSessionUserState(2, 2, "ana", true, true); got != "" {
		t.Errorf("locked session = %q, want empty", got)
	}
	if got := consoleSessionUserState(2, 2, "ana", false, false); got != "" {
		t.Errorf("non-Default desktop = %q, want empty", got)
	}
	if got := consoleSessionUserState(2, 2, "ana", false, true); got != "2:ana" {
		t.Errorf("unlocked Default session = %q, want 2:ana", got)
	}
}
