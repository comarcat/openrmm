// Package protocol defines the JSON messages exchanged between the agent and the
// server over the persistent WebSocket connection.
package protocol

import (
	"encoding/json"
	"time"
)

// Message types (the "type" field of Envelope).
const (
	MsgRegister                      = "register"                         // agent -> server
	MsgRegistered                    = "registered"                       // server -> agent
	MsgError                         = "error"                            // server -> agent
	MsgHeartbeat                     = "heartbeat"                        // agent -> server
	MsgInventory                     = "inventory"                        // agent -> server
	MsgJob                           = "job"                              // server -> agent
	MsgJobCancel                     = "job_cancel"                       // server -> agent: kill a running job
	MsgJobResult                     = "job_result"                       // agent -> server
	MsgJobResultAck                  = "job_result_ack"                   // server -> agent: job_result persisted, drop it from the outbox
	MsgRemoteStart                   = "remote_start"                     // server -> agent: open a remote session
	MsgRemoteStatus                  = "remote_status"                    // agent -> server: remote session state
	MsgCredentialRotate              = "credential_rotate"                // server -> agent: persist a replacement control credential
	MsgCredentialRotated             = "credential_rotated"               // agent -> server: replacement persisted; reconnect commits it
	MsgCredentialRotationCancel      = "credential_rotation_cancel"       // server -> agent: restore the previous credential
	MsgCredentialRotationCanceled    = "credential_rotation_canceled"     // agent -> server: restoration persisted
	MsgCredentialRotationCanceledAck = "credential_rotation_canceled_ack" // server -> agent: restoration confirmation recorded

	MsgRemoteQuery       = "remote_query"        // server -> agent: read a remote-provider value on demand
	MsgRemoteQueryResult = "remote_query_result" // agent -> server: reply to a remote_query
	MsgRunCheck          = "run_check"           // server -> agent: execute a monitoring check
	MsgCheckResult       = "check_result"        // agent -> server: raw check outcome
	MsgCheckResultAck    = "check_result_ack"    // server -> agent: check result persisted, drop it from the outbox

	MsgPatchScan    = "patch_scan"    // server -> agent: scan for missing OS patches
	MsgPatchReport  = "patch_report"  // agent -> server: list of missing patches
	MsgPatchInstall = "patch_install" // server -> agent: install approved patches
	MsgPatchResult  = "patch_result"  // agent -> server: per-patch install outcome
	MsgReboot       = "reboot"        // server -> agent: reboot the host
)

// Patch classifications (normalized across OSes).
const (
	PatchSecurity  = "security"
	PatchCritical  = "critical"
	PatchImportant = "important"
	PatchModerate  = "moderate"
	PatchOptional  = "optional"
	PatchOther     = "other"
)

// PatchScanMsg asks the agent to scan for missing OS patches and reply with a
// PatchReportMsg.
type PatchScanMsg struct {
	RequestID       string `json:"request_id,omitempty"`
	RefreshMetadata bool   `json:"refresh_metadata,omitempty"`
}

// Scan modes describe how this report was obtained, not the age of host files.
const (
	PatchScanCached    = "cached"
	PatchScanRefreshed = "refreshed"
	PatchScanNative    = "native"
	PatchScanLegacy    = "legacy"
)

// SafePatchScanError discards untrusted command output, repository URLs and secrets.
func SafePatchScanError(code string) string {
	switch code {
	case "busy", "timeout", "permission", "output_limit", "refresh_failed", "scan_failed", "unsupported", "offline", "refresh_unverified":
		return code
	case "":
		return ""
	default:
		return "scan_failed"
	}
}

// PatchItem is one missing patch reported by the agent.
type PatchItem struct {
	Identifier     string   `json:"identifier"` // KB id / package name / advisory id
	Title          string   `json:"title"`
	Classification string   `json:"classification"`
	KB             string   `json:"kb,omitempty"`
	CVEs           []string `json:"cves,omitempty"`
	RebootRequired bool     `json:"reboot_required"`
	Version        string   `json:"version,omitempty"` // available version
}

// PatchReportMsg is the agent's current set of missing patches.
type PatchReportMsg struct {
	RequestID string      `json:"request_id,omitempty"`
	ScanMode  string      `json:"scan_mode,omitempty"`
	ErrorCode string      `json:"error_code,omitempty"`
	OS        string      `json:"os"`
	Patches   []PatchItem `json:"patches"`
	Error     string      `json:"error,omitempty"`
}

// PatchInstallMsg tells the agent to install explicitly approved patch
// identifiers. An empty list is invalid and must never mean "install all".
type PatchInstallMsg struct {
	RequestID   string   `json:"request_id"`
	Identifiers []string `json:"identifiers"`
}

// PatchResultItem is the per-patch install outcome.
type PatchResultItem struct {
	Identifier     string `json:"identifier"`
	Success        bool   `json:"success"`
	RebootRequired bool   `json:"reboot_required"`
	Error          string `json:"error,omitempty"`
}

// PatchResultMsg reports the outcome of a PatchInstallMsg.
type PatchResultMsg struct {
	RequestID      string            `json:"request_id"`
	Results        []PatchResultItem `json:"results"`
	RebootRequired bool              `json:"reboot_required"`
}

// RebootMsg asks the agent to reboot the host (optionally after a delay).
type RebootMsg struct {
	DelaySeconds int `json:"delay_seconds,omitempty"`
}

// Envelope wraps every WebSocket frame.
// HeartbeatMsg is the agent's periodic keep-alive. LoggedInUser is the user of
// the device's active interactive session ("" when no one is logged in); an
// agent older than 0.11 sends no field at all, which leaves the stored value
// alone.
type HeartbeatMsg struct {
	LoggedInUser *string       `json:"logged_in_user,omitempty"`
	Reboot       *RebootStatus `json:"reboot,omitempty"`
}

type Envelope struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// DeviceKeyUnavailable is RegisterReq.DeviceKeyStatus when an agent that
// supports encryption could not read its identity key.
const DeviceKeyUnavailable = "unavailable"

// RegisterReq is the first message an agent sends. On first enrollment it carries
// an EnrollToken; afterwards it carries its AgentID + AgentToken.
type RegisterReq struct {
	EnrollToken string `json:"enroll_token,omitempty"`
	AgentID     string `json:"agent_id,omitempty"`
	AgentToken  string `json:"agent_token,omitempty"`
	Hostname    string `json:"hostname"`
	// ComputerName is the Computer Name set on a Mac, sent beside the hostname
	// the OS reports (which on some networks is a name the network gives the Mac).
	// Other OSes and older agents leave it empty.
	ComputerName    string `json:"computer_name,omitempty"`
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	Version         string `json:"version"`
	DevicePublicKey string `json:"device_public_key,omitempty"`
	// DeviceKeyStatus is "unavailable" when an agent that supports encryption
	// could not read its identity key (DevicePublicKey is then empty). An older
	// agent never sends it, which tells the two cases apart.
	DeviceKeyStatus string `json:"device_key_status,omitempty"`
}

// RegisterResp returns the durable identity the agent should persist locally.
type RegisterResp struct {
	AgentID                    string `json:"agent_id"`
	AgentToken                 string `json:"agent_token"`
	CancelCredentialRotationID string `json:"cancel_credential_rotation_id,omitempty"`
}

// CredentialRotateMsg carries a replacement identity over the already-
// authenticated WSS channel. The agent persists it and reconnects with it; that
// registration atomically commits the rotation.
type CredentialRotateMsg struct {
	RotationID string `json:"rotation_id"`
	AgentToken string `json:"agent_token"`
}

type CredentialRotatedMsg struct {
	RotationID string `json:"rotation_id"`
}

type CredentialRotationCancelMsg struct {
	RotationID string `json:"rotation_id"`
}

// JobMsg is a job pushed to the agent for execution.
type JobMsg struct {
	// ExpiresAt is an absolute start deadline for an autonomous dispatch. Zero
	// preserves the delivery semantics of jobs approved by a human.
	ExpiresAt time.Time `json:"expires_at,omitzero"`
	JobID     string    `json:"job_id"`
	Type      string    `json:"type"`
	Shell     string    `json:"shell"`
	Script    string    `json:"script"`
	// TimeoutSec is the maximum execution time in seconds for this job (5..86400).
	// Agents that predate this field ignore it and keep their 10-minute default;
	// updated agents enforce it and fall back to 10 minutes when 0 or out of range.
	TimeoutSec int `json:"timeout_sec,omitempty"`
	// Params are a released library script's declared parameters. The agent
	// passes each one as an OPENRMM_PARAM_<NAME> environment variable and never
	// splices it into the script text. Agents before 0.10.0 ignore them, which
	// is why the server refuses such jobs for them.
	Params map[string]string `json:"params,omitempty"`
	// Vars are script variables and built-in device context. The agent sets
	// each one as an environment variable of that exact name and never splices
	// it into the script text. Agents before 0.11.0 ignore the field.
	Vars       map[string]string `json:"vars,omitempty"`
	SecretVars []string          `json:"secret_vars,omitempty"`
	// ExecutionMode is the privilege tier the script runs in: ExecSandboxed or
	// ExecElevated (RFC #349). A server that predates the field sends none,
	// which the agent reads as elevated, what such a server always meant. A
	// value the agent does not know is refused rather than guessed at.
	// Agents before 0.15.0 ignore the field, so the server refuses to dispatch
	// sandboxed jobs to them.
	ExecutionMode string `json:"execution_mode,omitempty"`
	// SandboxNetwork optionally restricts outbound network access for a
	// sandboxed run ("none" enables an isolated network namespace on Linux).
	SandboxNetwork string `json:"sandbox_network,omitempty"`
	// ConstrainedLanguage optionally forces PowerShell ConstrainedLanguageMode
	// for a sandboxed PowerShell script on Windows.
	ConstrainedLanguage bool `json:"constrained_language,omitempty"`
	// ScriptID identifies the library script this job was built from (empty
	// for ad-hoc scripts). Endpoints with hardened local policies never trust
	// ScriptID alone; they require ScriptSignature to verify against a pinned
	// operator public key.
	ScriptID string `json:"script_id,omitempty"`
	// ScriptSignature is an offline Ed25519 signature over the library
	// script's canonical payload ("rmm-script-ed25519-v1 <base64>").
	ScriptSignature string `json:"script_signature,omitempty"`
	// ScriptParamDefs and ScriptVarNames carry the signed script's declared
	// parameter schemas and variable names so the endpoint reconstructs the
	// exact signed payload and verifies runtime Params and Vars locally.
	ScriptParamDefs []ScriptParamDef `json:"script_param_defs,omitempty"`
	ScriptVarNames  []string         `json:"script_var_names,omitempty"`
}

// Execution modes, as they travel (models.ExecSandboxed and models.ExecElevated
// on the server).
const (
	ExecSandboxed = "sandboxed"
	ExecElevated  = "elevated"

	// SandboxNetworkNone requests an isolated network namespace (no outbound
	// network) for a sandboxed script on Linux.
	SandboxNetworkNone = "none"
)

// ResolveExecutionMode is the mode a script runs in for a mode the server
// sent: none means elevated (a server that predates the field), and anything
// that is not one of the two is an error, so a mode this agent does not
// understand never runs as another.
func ResolveExecutionMode(mode string) (string, bool) {
	switch mode {
	case "":
		return ExecElevated, true
	case ExecSandboxed, ExecElevated:
		return mode, true
	default:
		return "", false
	}
}

// JobCancelMsg asks the agent to kill a running job's process.
type JobCancelMsg struct {
	JobID string `json:"job_id"`
}

// JobResultMsg is returned by the agent after running a job.
type JobResultMsg struct {
	JobID    string `json:"job_id"`
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	Success  bool   `json:"success"`
	// NotStarted says the agent refused the job before running anything: an
	// autonomous job past its start deadline, which an endpoint whose clock
	// runs ahead of the server's reaches already expired. Nothing ran, so the
	// failure says nothing about the script and does not count toward its
	// release's failure streak.
	NotStarted bool `json:"not_started,omitempty"`
}

// JobResultAckMsg confirms the server durably recorded a job_result, so the
// agent can drop it from its retry outbox. Without this the agent keeps the
// result and re-sends it after a reconnect until acknowledged (at-least-once
// delivery), so a dropped connection can't strand a finished job in "sent".
type JobResultAckMsg struct {
	JobID string `json:"job_id"`
}

// InventoryMsg carries a snapshot of agent state.
type InventoryMsg struct {
	Data json.RawMessage `json:"data"`
}

// RemoteStartMsg tells the agent to connect a remote module to a brokered relay.
// AgentTicket is a single-use proof and must never be placed in a URL or log.
// Kind selects which module:
//   - "desktop" (or empty): the media sidecar (screen capture + input)
//   - "files": the media sidecar in file-transfer-only mode — NO screen capture
//   - "terminal": an elevated interactive shell on a PTY, run in the agent itself
type RemoteStartMsg struct {
	SessionID   string `json:"session_id"`
	AgentTicket string `json:"agent_ticket"`
	// Token is a temporary compatibility field for agents released before the
	// session-ticket handshake. New agents must use AgentTicket instead.
	Token string `json:"token,omitempty"`
	// RelayURL is retained for wire compatibility with pre-ticket releases.
	// Agents derive the relay from their configured control origin.
	RelayURL   string `json:"relay_url,omitempty"`
	Kind       string `json:"kind,omitempty"`
	AllowFiles *bool  `json:"allow_files,omitempty"`
	// NoChat: the sidecar opens no chat window for this session (a guest's).
	NoChat bool `json:"no_chat,omitempty"`
	// E2E requires end-to-end encryption (rmm-e2e-p256-aes256gcm-v1) on /ws/remote.
	E2E       bool   `json:"e2e,omitempty"`
	ViewerKey string `json:"viewer_key,omitempty"`
	// GuestMode ("view" or "control") instructs the endpoint sidecar to enforce
	// the guest allowlist and disable clipboard/file channels at the source.
	GuestMode string `json:"guest_mode,omitempty"`
}

// Remote session kinds (RemoteStartMsg.Kind).
const (
	RemoteKindDesktop  = "desktop"
	RemoteKindFiles    = "files"
	RemoteKindTerminal = "terminal"
)

// Remote query kinds (RemoteQueryMsg.Kind).
const (
	RemoteQueryRustDeskID   = "rustdesk_id" // read the locally-installed RustDesk peer id
	RemoteQueryCapabilities = "remote_capabilities"
)

// RemoteCapabilities is a conservative preflight report for the native desktop
// provider. Unknown deliberately means the agent cannot safely confirm support.
type RemoteCapabilities struct {
	Capture       string `json:"capture"`        // available | unavailable | unknown
	Input         string `json:"input"`          // available | unavailable | unknown
	Backend       string `json:"backend"`        // windows_gdi | xorg | wayland | coregraphics | none
	DisplayServer string `json:"display_server"` // xorg | wayland | headless | unknown
	ReasonCode    string `json:"reason_code,omitempty"`
}

// RemoteQueryMsg asks the agent to read a remote-provider value on demand (e.g.
// the RustDesk peer id when a technician clicks "Open with RustDesk"). The agent
// replies with a RemoteQueryResultMsg carrying the same RequestID.
type RemoteQueryMsg struct {
	RequestID string `json:"request_id"`
	Kind      string `json:"kind"`
}

// RemoteQueryResultMsg is the agent's reply to a RemoteQueryMsg. Exactly one of
// Value / Error is meaningful.
type RemoteQueryResultMsg struct {
	RequestID string `json:"request_id"`
	Value     string `json:"value,omitempty"`
	Error     string `json:"error,omitempty"`
}

// RunCheckMsg asks the agent to execute a monitoring check. The agent returns a
// raw value/output; the server applies thresholds and computes the status.
type RunCheckMsg struct {
	CheckID     string          `json:"check_id"`
	ExecutionID string          `json:"execution_id,omitempty"`
	Type        string          `json:"type"`
	Config      json.RawMessage `json:"config"`
	TimeoutSec  int             `json:"timeout_sec,omitempty"`
	// ExecutionMode is the privilege tier a script check runs in, as on JobMsg.
	// The other check types run built-in code and ignore it.
	ExecutionMode string `json:"execution_mode,omitempty"`
}

// CheckResultMsg is the raw outcome of a check on the endpoint.
type CheckResultMsg struct {
	CheckID     string   `json:"check_id"`
	ExecutionID string   `json:"execution_id,omitempty"`
	Value       *float64 `json:"value,omitempty"` // numeric checks: free %, load %, or exit code
	Output      string   `json:"output"`
	Success     bool     `json:"success"` // boolean checks: reachable / running / exit==0
	// TimedOut says the agent stopped this run at the check's timeout. The
	// server then applies the check's timeout policy to it, as it does to a
	// timeout it records itself. Agents before 0.12.0 never set it.
	TimedOut bool `json:"timed_out,omitempty"`
}

type CheckResultAckMsg struct {
	ExecutionID string `json:"execution_id"`
}
