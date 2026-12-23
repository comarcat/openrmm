package main

import "testing"

// Locking the screen stops an approval, but the person is still signed in: the
// device list must keep naming them.
func TestLockedScreenOnlyMattersForApprovals(t *testing.T) {
	prev := sessionLocked
	t.Cleanup(func() { sessionLocked = prev })
	asked := 0
	sessionLocked = func(uint32) bool { asked++; return true }

	_ = loggedInUser()
	if asked != 0 {
		t.Error("the heartbeat's user depends on the screen lock")
	}
	if got := interactiveApprovalUser(); got != "" || asked != 1 {
		t.Errorf("approval user on a locked screen = %q (lock checked %d times), want none", got, asked)
	}
}
