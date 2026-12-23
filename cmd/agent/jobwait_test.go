package main

import (
	"testing"
	"time"
)

func TestWaitJobExit(t *testing.T) {
	const every = time.Millisecond
	// states answers each poll in turn and repeats the last one.
	states := func(polls *int, s ...bool) func() bool {
		return func() bool {
			i := min(*polls, len(s)-1)
			*polls++
			return s[i]
		}
	}

	// Slow to start, then runs, then exits: only the exit counts.
	polls := 0
	if !waitJobExit(states(&polls, false, false, false, true, true, false), time.Minute, time.Minute, every) || polls != 6 {
		t.Errorf("a slow start was taken for an exit after %d polls, want 6", polls)
	}
	// Never starts: gone once the grace is over.
	polls = 0
	start := time.Now()
	if !waitJobExit(states(&polls, false), 30*time.Millisecond, time.Minute, every) {
		t.Error("a job that never started was reported as running")
	}
	if waited := time.Since(start); waited < 30*time.Millisecond {
		t.Errorf("gave up on a starting job after %v", waited)
	}
	// Still running at the limit.
	polls = 0
	if waitJobExit(states(&polls, true), time.Minute, 20*time.Millisecond, every) {
		t.Error("a running job was reported as exited")
	}
}
