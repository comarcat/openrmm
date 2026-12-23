// Package models defines the core domain types persisted by the RMM backend.
package models

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Agent status values.
const (
	AgentOnline  = "online"
	AgentOffline = "offline"
	AgentRevoked = "revoked"
)

// Job lifecycle status values.
const (
	JobAwaitingApproval = "awaiting_approval" // proposed (e.g. by the AI), not yet allowed to run
	JobPending          = "pending"           // approved, queued, waiting for the agent
	JobSent             = "sent"              // delivered to a connected agent
	JobRunning          = "running"
	JobCompleted        = "completed"
	JobFailed           = "failed"
	JobRejected         = "rejected" // a human declined the proposal
)

// Job type values.
const (
	JobRunScript = "run_script"
	// JobDeviceQuery runs one of the agent's built-in read-only queries
	// (protocol.DeviceQuery*). Its Script holds the query request as JSON; no
	// shell is involved and no code is sent to the device.
	JobDeviceQuery = "device_query"
)

// How a job came to run without a person approving it at the time
// (docs/23-ai-autonomy.md). Empty for every other job.
const (
	AutonomyNone        = ""
	AutonomyQuery       = "query"       // a read-only device query the user's role allows
	AutonomyPreapproved = "preapproved" // a library script an admin released in advance
)

// MinAgentVersionAutonomy is the first agent release that answers device
// queries and passes a script's parameters through its environment. An older
// agent would run a parameterised script without its parameters, so the server
// refuses both up front.
const MinAgentVersionAutonomy = "0.10.0"

// MinAgentVersionScriptVars is the first agent that reads the vars field of a
// job and sets those environment variables. An older agent would run the
// script without them.
const MinAgentVersionScriptVars = "0.11.0"

// MinAgentVersionCheckVars is the first agent whose varEnv accepts the
// RMM_CHECK_* and RMM_ALERT_ID built-ins (and the raised total variable cap).
// Older agents reject any RMM_* name outside the original six device built-ins,
// so the server withholds check built-ins from agents below this version.
const MinAgentVersionCheckVars = "0.14.0"

// MinAgentVersionRemoteApproval is the first agent that enforces end-user
// remote access approval fail-closed (checking live interactive user presence,
// verifying the sidecar version, and reporting tamper-proof consent outcomes).
const MinAgentVersionRemoteApproval = "0.15.0"

// DefaultRemoteApprovalTimeoutSec is how long a remote access approval prompt
// waits for the end user before automatically denying the session (10 minutes).
const DefaultRemoteApprovalTimeoutSec = 600

// Remote consent outcomes reported by the endpoint agent over /ws/agent.
const (
	RemoteConsentApproved    = "approved"
	RemoteConsentDenied      = "denied"
	RemoteConsentTimeout     = "timeout"
	RemoteConsentNoUser      = "no_user"
	RemoteConsentUnsupported = "unsupported"
)

// RemoteCloseEndedByUser is the WebSocket code an endpoint closes the relay
// with when the person at the device ends an approval-gated session. It travels
// outside the end-to-end encryption, so the server can audit it and tell the
// viewer.
const RemoteCloseEndedByUser = 4414

// ValidRemoteConsentDecision reports whether decision is a known consent outcome.
func ValidRemoteConsentDecision(decision string) bool {
	switch decision {
	case RemoteConsentApproved, RemoteConsentDenied, RemoteConsentTimeout, RemoteConsentNoUser, RemoteConsentUnsupported:
		return true
	default:
		return false
	}
}

// CleanRemoteDisplayName normalizes a technician or requester name for display
// in native endpoint prompts and chat windows: valid UTF-8, single line, no
// control/formatting/line-separator characters, trimmed, and bounded to 60 runes.
func CleanRemoteDisplayName(s string) string {
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	lastSpace := false
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			continue
		}
		if r == ' ' || r == '\u00a0' {
			if lastSpace || n == 0 {
				continue
			}
			lastSpace = true
			b.WriteByte(' ')
			n++
		} else {
			lastSpace = false
			b.WriteRune(r)
			n++
		}
		if n >= 60 {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// CleanRemoteText normalizes operator-facing single-line text such as AI/MCP
// proposal reasons: valid UTF-8, strips control, Unicode formatting/bidi (Cf),
// and line/paragraph separators (Zl, Zp), collapses whitespace to single ASCII
// spaces, trims, and optionally bounds to maxRunes (when maxRunes > 0).
func CleanRemoteText(s string, maxRunes int) string {
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	lastSpace := false
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			if r == '\n' || r == '\r' || r == '\t' {
				if !lastSpace && n > 0 {
					lastSpace = true
					b.WriteByte(' ')
					n++
				}
			}
			continue
		}
		if unicode.IsSpace(r) {
			if lastSpace || n == 0 {
				continue
			}
			lastSpace = true
			b.WriteByte(' ')
			n++
		} else {
			lastSpace = false
			b.WriteRune(r)
			n++
		}
		if maxRunes > 0 && n >= maxRunes {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// Supported script shells.
const (
	ShellBash       = "bash"
	ShellSh         = "sh"
	ShellPowerShell = "powershell"
	ShellCmd        = "cmd"
	ShellPython     = "python"
)

// MinAgentVersionPython is the first agent release that can run a Python
// script. Older agents answer "unsupported shell", which is a clear failure but
// only after the job has been dispatched and waited on — so the server refuses
// the job up front instead. Raise this only when the execution contract changes.
const MinAgentVersionPython = "0.4.9"

// SupportedShell reports whether the agent has an explicit execution path for a
// shell. Unknown values must never silently fall back to Bash.
func SupportedShell(shell string) bool {
	switch shell {
	case ShellBash, ShellSh, ShellPowerShell, ShellCmd, ShellPython:
		return true
	default:
		return false
	}
}

// MinAgentVersionFor returns the agent version a shell requires, or "" when
// every agent that can report a version can run it.
//
// Only shells added after the first release need a floor: bash, sh, powershell
// and cmd have been executable since the beginning, so gating them would refuse
// work that would in fact succeed.
func MinAgentVersionFor(shell string) string {
	if shell == ShellPython {
		return MinAgentVersionPython
	}
	return ""
}

// AgentVersionAtLeast compares a reported agent version against a minimum.
//
// An unparseable or missing version reports false: agents self-report this
// string, so treating "unknown" as new enough would let exactly the endpoints
// whose state is least trustworthy past a gate that exists to protect them.
func AgentVersionAtLeast(reported, minimum string) bool {
	got, ok := parseVersion(reported)
	if !ok {
		return false
	}
	want, ok := parseVersion(minimum)
	if !ok {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return got[i] > want[i]
		}
	}
	return true
}

// parseVersion splits a plain major.minor.patch, tolerating a leading "v".
// Anything else — a pre-release suffix, a build tag, a short version — is not
// something to guess at, so it fails rather than being partially understood.
func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// Agent is a managed endpoint.
type Agent struct {
	// RebootStatus is the last OS observation; pending is retained across unknown
	// reports. CheckedAt and RebootObservationFresh make stale/legacy data visible
	// rather than healthy, without depending on browser clock accuracy.
	RebootPending          bool       `json:"reboot_pending"`
	RebootStatus           string     `json:"reboot_status"`
	RebootReason           string     `json:"reboot_reason"`
	RebootCheckedAt        *time.Time `json:"reboot_checked_at,omitempty"`
	RebootObservationFresh *bool      `json:"reboot_observation_fresh,omitempty"`
	RebootPendingSince     *time.Time `json:"reboot_pending_since,omitempty"`
	RebootRequestedAt      *time.Time `json:"reboot_requested_at,omitempty"`
	RebootObservedAt       *time.Time `json:"reboot_observed_at,omitempty"`

	// MonitoringScopeSince is a server-side provenance marker, never client input.
	MonitoringScopeSince time.Time `json:"-"`
	ID                   string    `json:"id"`
	// Hostname is the name the console shows for the device: ReportedHostname,
	// or on a Mac its ComputerName when devices.macos_name asks for it
	// (ShownHostname). ReportedHostname is the hostname the OS reports, and
	// ComputerName the Computer Name a Mac reports (empty on other OSes and on
	// agents that predate it). All three come from the device.
	Hostname         string     `json:"hostname"`
	ReportedHostname string     `json:"reported_hostname,omitempty"`
	ComputerName     string     `json:"computer_name,omitempty"`
	Description      string     `json:"description"`
	Note             string     `json:"note"`
	OS               string     `json:"os"`
	Arch             string     `json:"arch"`
	Version          string     `json:"version"`
	Status           string     `json:"status"`
	SiteID           *string    `json:"site_id,omitempty"`
	GroupID          *string    `json:"group_id,omitempty"`
	Tags             []string   `json:"tags"`
	MeshID           *string    `json:"mesh_id,omitempty"`
	LastSeen         *time.Time `json:"last_seen,omitempty"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	// EnrollTokenID is the install token that admitted the device, so the
	// devices a leaked mass-deployment token enrolled can be found and removed.
	EnrollTokenID *string `json:"enroll_token_id,omitempty"`
	// OSRole is the role detected from the device's inventory (Windows product
	// type or edition name; macOS is a workstation; Linux has none).
	// RoleOverride is an administrator's correction and wins over it. Role is
	// the one in effect; policy assignments filter on it.
	OSRole       string `json:"os_role"`
	RoleOverride string `json:"role_override"`
	Role         string `json:"role"`
	// LoggedInUser is the user of the active interactive session as the agent
	// last reported it (DOMAIN\user on Windows), "" when no one is logged in;
	// LoggedInUserSince is when it last changed.
	LoggedInUser      string     `json:"logged_in_user"`
	LoggedInUserSince *time.Time `json:"logged_in_user_since,omitempty"`
	// LastLoggedInUser is the last user the agent reported logged in, kept
	// after they log off; LastLoggedInUserAt is when it last reported them.
	LastLoggedInUser   string     `json:"last_logged_in_user"`
	LastLoggedInUserAt *time.Time `json:"last_logged_in_user_at,omitempty"`
	// LastBootAt is when the device last booted: when the server stored its
	// latest inventory minus the uptime reported in it. Nil until then.
	LastBootAt *time.Time `json:"last_boot_at,omitempty"`
	// DevicePublicKey is the device's pinned ECDSA P-256 identity key for E2E
	// remote sessions (empty only on pre-0.13 agents before upgrade).
	DevicePublicKey string `json:"device_public_key,omitempty"`
	// DeviceKeyIssue is set while the device presents a different identity key
	// than the pinned one, or none: native remote sessions pause until an
	// administrator reviews it. One of the DeviceKey* constants, or empty.
	DeviceKeyIssue string `json:"device_key_issue,omitempty"`
	// PendingDevicePublicKey is the last key presented that differs from the
	// pinned one; an administrator may approve exactly this key.
	PendingDevicePublicKey string     `json:"pending_device_public_key,omitempty"`
	DeviceKeyIssueSince    *time.Time `json:"device_key_issue_since,omitempty"`
	DeviceKeyIssueSeenAt   *time.Time `json:"device_key_issue_seen_at,omitempty"`
	DeviceKeyIssueIP       string     `json:"device_key_issue_ip,omitempty"`
	DeviceKeyIssueVersion  string     `json:"device_key_issue_version,omitempty"`
	DeviceKeyIssueCount    int        `json:"device_key_issue_count,omitempty"`
	// DeviceKeyChangedAt/By record the last approved key change, so a browser
	// that remembered the previous key can show who approved the new one.
	DeviceKeyChangedAt *time.Time `json:"device_key_changed_at,omitempty"`
	DeviceKeyChangedBy string     `json:"device_key_changed_by,omitempty"`
	// RemoteApprovalRequired is this device's explicit remote-access approval
	// override (nil = inherit from department -> site -> client -> false).
	RemoteApprovalRequired *bool `json:"remote_approval_required"`
	// EffectiveRemoteApproval is the resolved policy currently in effect.
	EffectiveRemoteApproval bool `json:"effective_remote_approval"`
	// RemoteApprovalSource identifies which hierarchy level decided
	// EffectiveRemoteApproval: "agent", "group", "site", "client", or "default".
	RemoteApprovalSource string `json:"remote_approval_source,omitempty"`
}

// Device identity key issues (Agent.DeviceKeyIssue).
const (
	// DeviceKeyChanged: the device presented a different key than the pinned one.
	DeviceKeyChanged = "changed"
	// DeviceKeyMissing: an agent that supports encryption could not read its key.
	DeviceKeyMissing = "missing"
	// DeviceKeyOutdated: an agent without encryption support runs on a device
	// whose key is pinned (an older agent installed over a newer one, or a
	// restored snapshot).
	DeviceKeyOutdated = "outdated"
	// DeviceKeyDuplicate: more than one machine uses this device identity (a
	// cloned disk image, for instance).
	DeviceKeyDuplicate = "duplicate"
)

// Job execution timeout bounds, shared by scheduled tasks, ad-hoc jobs, bulk
// deployments, API validation, AI/MCP tools, and the agent.
const (
	DefaultJobTimeoutSec       = 600   // 10 minutes (historical agent default)
	MaxAutonomousJobTimeoutSec = 600   // 10 minutes: longer AI runs always require human approval
	MinJobTimeoutSec           = 5     // 5 seconds
	MaxJobTimeoutSec           = 86400 // 24 hours
)

// ValidateJobTimeout enforces the allowed bounds on an explicitly supplied
// timeout_sec value (5s..24h). Zero is rejected so explicit 0 cannot silently
// fall back to the default when a caller provides the field.
func ValidateJobTimeout(sec int) error {
	if sec < MinJobTimeoutSec || sec > MaxJobTimeoutSec {
		return fmt.Errorf("timeout_sec must be between %d and %d", MinJobTimeoutSec, MaxJobTimeoutSec)
	}
	return nil
}

// NormalizeJobTimeout returns DefaultJobTimeoutSec when sec is 0 (omitted in
// Go structs), or validates sec against MinJobTimeoutSec..MaxJobTimeoutSec.
func NormalizeJobTimeout(sec int) (int, error) {
	if sec == 0 {
		return DefaultJobTimeoutSec, nil
	}
	if err := ValidateJobTimeout(sec); err != nil {
		return 0, err
	}
	return sec, nil
}

// TimeoutSecError is an explicit timeout_sec a request body carried and that
// was refused. Handlers that answer other decode failures with a generic
// "invalid body" report this one as is, so the caller learns the bounds.
type TimeoutSecError struct{ msg string }

func (e *TimeoutSecError) Error() string { return e.msg }

// OptionalTimeoutSec is an optional timeout_sec field in a request body. An
// omitted field leaves Set false and the caller's fallback applies; anything
// present must be a whole number of seconds within the bounds. An explicit
// null, 0, a fraction or a string is refused instead of falling back to the
// default, and so is a second timeout_sec key (Go matches keys without regard
// to case, so "TIMEOUT_SEC" counts as the same field).
type OptionalTimeoutSec struct {
	Set   bool
	Value int
}

func (o *OptionalTimeoutSec) UnmarshalJSON(data []byte) error {
	if o.Set {
		return &TimeoutSecError{msg: "timeout_sec given more than once"}
	}
	o.Set = true
	bounds := &TimeoutSecError{msg: fmt.Sprintf("timeout_sec must be a whole number of seconds between %d and %d", MinJobTimeoutSec, MaxJobTimeoutSec)}
	if strings.TrimSpace(string(data)) == "null" {
		return bounds
	}
	var v int
	if err := json.Unmarshal(data, &v); err != nil {
		return bounds
	}
	if ValidateJobTimeout(v) != nil {
		return bounds
	}
	o.Value = v
	return nil
}

// Resolve returns the explicit timeout, or fallback when the field was omitted.
func (o OptionalTimeoutSec) Resolve(fallback int) int {
	if o.Set {
		return o.Value
	}
	return fallback
}

// Job is a unit of work targeted at an agent (currently: run a script).
type Job struct {
	ID               string  `json:"id"`
	AgentID          string  `json:"agent_id"`
	Type             string  `json:"type"`
	Description      string  `json:"description"`
	Shell            string  `json:"shell"`
	Script           string  `json:"script"`
	TimeoutSec       int     `json:"timeout_sec"`
	Status           string  `json:"status"`
	RequiresApproval bool    `json:"requires_approval"`
	CreatedBy        string  `json:"created_by"`
	ApprovedBy       *string `json:"approved_by,omitempty"`
	// CreatedByName and ApprovedByName are the usernames behind CreatedBy and
	// ApprovedBy when those hold a user id (see store.jobCols), for display;
	// empty otherwise. Never stored.
	CreatedByName  string    `json:"created_by_name,omitempty"`
	ApprovedByName string    `json:"approved_by_name,omitempty"`
	TaskID         *string   `json:"task_id,omitempty"`
	BatchID        *string   `json:"batch_id,omitempty"`
	ExitCode       *int      `json:"exit_code,omitempty"`
	Stdout         string    `json:"stdout"`
	Stderr         string    `json:"stderr"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	// Autonomy says why the job ran without approval at the time: a device
	// query its creator's role allows, or a script released in advance. Empty
	// for every other job.
	Autonomy string `json:"autonomy,omitempty"`
	// ScriptID and Params are set for a released library script: the script it
	// was built from, and the declared parameters, which reach the device as
	// environment variables and never as script text.
	ScriptID *string           `json:"script_id,omitempty"`
	Params   map[string]string `json:"params,omitempty"`
	// Variables are the script-variable names snapshotted when the job was
	// created. The values are not stored on the job.
	Variables []string `json:"variables,omitempty"`
	// RequiresCheckVars marks a job started by an on_check_failure task.
	// At dispatch, if its task_check_runs row is gone (for example, deleted
	// while the device was offline), dispatch fails closed instead of running
	// the remediation without its check context.
	RequiresCheckVars bool `json:"-"`
}

// EnrollToken authorizes a new agent to register.
// The bounds on an install token. One token can enrol a whole fleet (mass
// deployment through a GPO, Intune or a script), so it may be used many times
// and for weeks, but never without end: a token that leaked stays usable only
// until it expires, is used up, or is revoked.
const (
	MaxEnrollTokenUses     = 10000
	MaxEnrollTokenTTL      = 90 * 24 * time.Hour
	DefaultEnrollTokenTTL  = 24 * time.Hour
	DefaultEnrollTokenUses = 1
)

type EnrollToken struct {
	ID string `json:"id"`
	// Token is the secret itself, present only in the answer that creates it:
	// the database keeps its SHA-256, like every other credential.
	Token       string     `json:"token,omitempty"`
	Description string     `json:"description"`
	UsesLeft    int        `json:"uses_left"`
	UsesTotal   int        `json:"uses_total"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	// Where the token places the agent. The command an operator copies does not
	// describe the placement — the token does — so a token bound to a department
	// is how a machine enrols straight into one.
	SiteID    *string `json:"site_id,omitempty"`
	GroupID   *string `json:"group_id,omitempty"`
	CreatedBy string  `json:"created_by"`
	// CreatedByName is the creator's username, in a listing.
	CreatedByName string     `json:"created_by_name,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	RevokedBy     *string    `json:"revoked_by,omitempty"`
}

// Inventory is the latest collected state of an agent.
type Inventory struct {
	AgentID     string          `json:"agent_id"`
	Data        json.RawMessage `json:"data"`
	CollectedAt time.Time       `json:"collected_at"`
}

// RemoteSession brokers a remote-access connection to an agent.
type RemoteSession struct {
	ID       string `json:"id"`
	AgentID  string `json:"agent_id"`
	Provider string `json:"provider"`
	Status   string `json:"status"`
	// Tickets are returned only once when a native session is brokered. Their
	// hashes, not raw values, are persisted by the server.
	ViewerTicket string `json:"viewer_ticket,omitempty"`
	AgentTicket  string `json:"-"`
	Token        string `json:"-"` // retained for external-provider internals
	ConnectURL   string `json:"connect_url"`
	// E2E reports whether the relayed session uses end-to-end encryption;
	// DevicePublicKey carries the agent's pinned P-256 key when brokered.
	E2E             bool   `json:"e2e"`
	DevicePublicKey string `json:"device_public_key,omitempty"`
	// RequireApproval reports whether the endpoint must obtain end-user
	// approval before starting screen capture or input injection.
	RequireApproval bool `json:"require_approval,omitempty"`
	// ConsentDecision records the one-shot endpoint consent outcome once decided.
	ConsentDecision string `json:"consent_decision,omitempty"`
	// MatchedBy says how an external provider finds the device: "node" (a
	// linked id) or "hostname" (a name another computer could share). It is
	// recorded in the remote.start audit entry and not stored with the session.
	MatchedBy string `json:"matched_by,omitempty"`
	// MeshAccount says which MeshCentral account a login token signs in as:
	// "personal" (the caller's own) or "shared"; empty without a login token.
	// Like MatchedBy, it goes to the audit entry, with the account's name, and
	// is not stored with the session.
	MeshAccount string    `json:"mesh_account,omitempty"`
	MeshUser    string    `json:"-"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// AuditEntry is an immutable record of a sensitive action.
type AuditEntry struct {
	ID        string          `json:"id"`
	Actor     string          `json:"actor"`
	Action    string          `json:"action"`
	Target    string          `json:"target"`
	Detail    json.RawMessage `json:"detail"`
	CreatedAt time.Time       `json:"created_at"`
}

// ChatSession groups a conversation with the AI.
type ChatSession struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	PinnedAt  *time.Time `json:"pinned_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// ChatMessage is one message in a chat session. tool_calls / tool_call_id mirror
// the OpenAI-compatible chat schema so history can be replayed to the model.
type ChatMessage struct {
	ID         string          `json:"id"`
	SessionID  string          `json:"session_id"`
	Role       string          `json:"role"`
	Content    string          `json:"content"`
	ToolCalls  json.RawMessage `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Name       string          `json:"name,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
}
