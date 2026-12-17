package models

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Execution modes: the privilege tier a script runs in (RFC #349).
//
// elevated runs with the agent's own rights (SYSTEM on Windows, root on Linux
// and macOS). It is what every script did before the field existed, so rows
// that predate it are elevated: nothing breaks silently.
//
// sandboxed is for scripts that do not need to change the operating system:
// monitoring checks, read-only diagnostics, non-administrative automation. It
// is the default for everything created from now on, so running with full
// rights is a decision somebody made and a reviewer can see, never something
// that happens because nobody chose.
//
// Every script, in either mode, is also bounded by the agent in processes,
// memory and lifetime (docs/05-agent-protocol.md).
const (
	ExecSandboxed = "sandboxed"
	ExecElevated  = "elevated"
)

// DefaultExecutionMode is the mode of anything created without one.
const DefaultExecutionMode = ExecSandboxed

// LegacyExecutionMode is the mode of every row that predates the field, and
// what an agent assumes when a server sends none.
const LegacyExecutionMode = ExecElevated

// MinAgentVersionExecutionMode is the first agent release that enforces
// execution_mode (sandboxed worker isolation, resource containment, and local
// endpoint policy). The server never sends a sandboxed script or script check
// to an older agent, so an outdated endpoint can never silently run a
// sandboxed workload with full privileges: the job is held, with a message to
// update the agent, until the device reports this version or later.
const MinAgentVersionExecutionMode = "0.15.0"

// StoredExecutionMode is the mode a row is written with: the one given, or
// sandboxed when the caller named none. An omission therefore can never grant
// full rights. An unknown value is passed on unchanged for the database to
// refuse, rather than being corrected into one that works.
func StoredExecutionMode(mode string) string {
	if mode == "" {
		return DefaultExecutionMode
	}
	return mode
}

// ValidExecutionMode reports whether mode is one of the two known modes.
func ValidExecutionMode(mode string) bool {
	return mode == ExecSandboxed || mode == ExecElevated
}

// ExecutionModeError is an execution_mode a request carried and that was
// refused. Handlers report it as is, so the caller learns the accepted values.
type ExecutionModeError struct{ msg string }

func (e *ExecutionModeError) Error() string { return e.msg }

func errExecutionMode() *ExecutionModeError {
	return &ExecutionModeError{msg: fmt.Sprintf("execution_mode must be %q or %q", ExecSandboxed, ExecElevated)}
}

// NormalizeExecutionMode validates an explicit mode. Unknown values are
// refused rather than coerced: a typo must never decide a privilege level.
func NormalizeExecutionMode(mode string) (string, error) {
	if !ValidExecutionMode(mode) {
		return "", errExecutionMode()
	}
	return mode, nil
}

// LeastPrivileged is the mode that results when two layers both have a say,
// such as a scheduled task and the library script it runs: elevated only when
// both ask for it. Each layer was reviewed with its own mode on screen, so
// raising either one later cannot raise what the other one approved.
func LeastPrivileged(a, b string) string {
	if a == ExecElevated && b == ExecElevated {
		return ExecElevated
	}
	return ExecSandboxed
}

// OptionalExecutionMode is an optional execution_mode field in a request body.
// An omitted field leaves Set false and the caller's fallback applies; anything
// present must be exactly one of the two modes. An explicit null, an empty
// string, another casing or a second execution_mode key (Go matches keys
// without regard to case) is refused instead of falling back to the default.
type OptionalExecutionMode struct {
	Set   bool
	Value string
}

func (o *OptionalExecutionMode) UnmarshalJSON(data []byte) error {
	if o.Set {
		return &ExecutionModeError{msg: "execution_mode given more than once"}
	}
	o.Set = true
	var v string
	if strings.TrimSpace(string(data)) == "null" || json.Unmarshal(data, &v) != nil {
		return errExecutionMode()
	}
	if !ValidExecutionMode(v) {
		return errExecutionMode()
	}
	o.Value = v
	return nil
}

// Resolve returns the explicit mode, or fallback when the field was omitted.
func (o OptionalExecutionMode) Resolve(fallback string) string {
	if o.Set {
		return o.Value
	}
	return fallback
}

// AgentReadsExecutionMode reports whether an agent of this version understands
// the execution_mode field. An unknown version reports false, like every other
// capability gate here.
func AgentReadsExecutionMode(version string) bool {
	return AgentVersionAtLeast(version, MinAgentVersionExecutionMode)
}

// HeldForAgentUpdate reports whether a job must wait for its agent to be
// updated: a sandboxed script that has not been sent yet, on an agent that
// predates execution_mode and would run it with full rights. It is the single
// rule behind both the dispatch hold and the "update the agent" message.
func HeldForAgentUpdate(jobType, mode, status, agentVersion string) bool {
	if jobType != JobRunScript || StoredExecutionMode(mode) != ExecSandboxed {
		return false
	}
	if status != JobAwaitingApproval && status != JobPending {
		return false
	}
	return !AgentReadsExecutionMode(agentVersion)
}
