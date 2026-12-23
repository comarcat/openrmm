package main

import "time"

// waitJobExit polls a launchd job until it has exited and reports true, or
// false once maxWait passes with the job still running. launchd can take
// seconds to start a program it has not run before, so a job that was never
// seen running only counts as gone after startGrace.
func waitJobExit(running func() bool, startGrace, maxWait, every time.Duration) bool {
	start := time.Now()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for started := false; ; <-ticker.C {
		waited := time.Since(start)
		switch {
		case running():
			started = true
			if waited >= maxWait {
				return false
			}
		case started || waited >= startGrace:
			return true
		}
	}
}
