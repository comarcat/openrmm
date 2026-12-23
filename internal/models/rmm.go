package models

import (
	"encoding/json"
	"time"

	"github.com/p1ngu/rmm/internal/protocol"
)

// Roles.
const (
	RoleAdmin    = "admin"
	RoleTech     = "tech"
	RoleReadOnly = "readonly"
)

// Check types.
const (
	CheckDiskSpace    = "diskspace"
	CheckMemory       = "memory"
	CheckCPULoad      = "cpuload"
	CheckPing         = "ping"
	CheckWinService   = "winservice"
	CheckLinuxService = protocol.CheckLinuxService
	CheckMacService   = protocol.CheckMacService
	CheckScript       = "script"
)

// Check / result statuses.
const (
	CheckUnknown = "unknown"
	CheckPassing = "passing"
	CheckWarning = "warning"
	CheckFailing = "failing"
)

// Durable check execution statuses.
const (
	CheckExecutionPending   = "pending"
	CheckExecutionCompleted = "completed"
	CheckExecutionTimedOut  = "timed_out"
	CheckExecutionCanceled  = "canceled"
)

// TimeoutPolicyCount records one failure when a run misses its deadline.
// TimeoutPolicyIgnore leaves the failure streak unchanged.
const (
	TimeoutPolicyCount  = "count"
	TimeoutPolicyIgnore = "ignore"
)

// What a timed-out execution already did to the failure counter.
// Empty means it was not counted, which includes an offline run marked unknown.
const (
	TimeoutEffectNone    = ""
	TimeoutEffectCounted = "counted"
	TimeoutEffectIgnored = "ignored"
)

// Task schedule kinds.
const (
	ScheduleInterval = "interval"
	ScheduleDaily    = "daily"
	ScheduleWeekly   = "weekly"
	// ScheduleCheckFailure has no schedule and no targets: the task runs on
	// the device whose linked check failed (TriggerCheckIDs).
	ScheduleCheckFailure = "on_check_failure"
)

// Limits of a task that runs on check failure.
const (
	DefaultTriggerCooldownSec = 900
	MinTriggerCooldownSec     = 60
	MaxTriggerCooldownSec     = 86400
	DefaultTriggerMaxRuns     = 3
	MaxTriggerMaxRuns         = 100
	MaxTriggerChecks          = 50
)

// Outcomes of a task_check_runs decision.
const (
	CheckRunStarted = "started" // the job was created
	CheckRunLimit   = "limit"   // trigger_max_runs reached in 24 hours
	CheckRunFailed  = "failed"  // the job could not be created
)

// Policy scope types.
const (
	ScopeClient = "client"
	ScopeSite   = "site"
	ScopeGroup  = "group"
	ScopeAgent  = "agent"
)

// Alert statuses & severities.
const (
	AlertNew        = "new"
	AlertAcked      = "acked"
	AlertSuppressed = "suppressed"
	AlertResolved   = "resolved"

	SeverityInfo    = "info"
	SeverityWarning = "warning"
	SeverityError   = "error"
)

const (
	AlertSourceCheck  = "check"
	AlertSourceTask   = "task"
	AlertSourceAgent  = "agent"
	AlertSourceSystem = "system"
)

const (
	AlertEventOpened       = "opened"
	AlertEventOccurrence   = "occurrence"
	AlertEventEscalated    = "escalated"
	AlertEventAcknowledged = "acknowledged"
	AlertEventResolved     = "resolved"
	AlertEventReopened     = "reopened"
	AlertEventSuppressed   = "suppressed"
	AlertEventUnsuppressed = "unsuppressed"
	// AlertEventTaskRun records a task that runs on check failure being
	// started, or not, for the alert.
	AlertEventTaskRun = "task_run"
)

const (
	SuppressionSilence     = "silence"
	SuppressionMaintenance = "maintenance"
)

// User is a console operator.
type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	// Email is optional: console-only accounts stay valid without one. It doubles
	// as the notification address, so a user without it simply receives no mail.
	Email       string    `json:"email"`
	Permissions []string  `json:"permissions,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	TOTPEnabled bool      `json:"totp_enabled"`
	// DisabledAt withdraws access without deleting the account, so what the user
	// did stays on the record. Nil means active; the timestamp answers "when was
	// this revoked", which is the question an incident review asks.
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
	// EmailVerifiedAt is when the owner confirmed the current address. Alert
	// mail through the operator's shared service goes only to confirmed
	// addresses; changing the address clears it.
	EmailVerifiedAt *time.Time `json:"email_verified_at,omitempty"`
	// SSO is whether the account signs in through single sign-on only: linked
	// to a provider identity, or marked to be before its first sign-in (a
	// managed service's owner). Listed for the users screen; it has no effect
	// while single sign-on is off.
	SSO bool `json:"sso"`
	// MeshCentralUser is the MeshCentral account this user's remote sessions
	// sign in as when the server mints login tokens; "" for none. Only an
	// administrator with access to every device sets it: the account carries
	// MeshCentral's own permissions, which OpenRMM's scopes do not reach.
	MeshCentralUser string `json:"meshcentral_user"`
}

// Disabled reports whether this account may still authenticate.
func (u User) Disabled() bool { return u.DisabledAt != nil }

// UserScope restricts a user's access to a client/site/group/agent subtree. A user
// with no scopes has full access. Applies to tech/readonly; admins are full.
type UserScope struct {
	ScopeType string `json:"scope_type"` // client | site | group | agent
	ScopeID   string `json:"scope_id"`
}

// APITokenInfo is a stored API token (without the secret).
type APITokenInfo struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Role      string     `json:"role"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"` // nil = never expires
}

// DeviceGroup is a department under a site (Company > Site > Department).
// SiteID binds it to the hierarchy so a group never spans companies/sites.
type DeviceGroup struct {
	ID                     string    `json:"id"`
	Name                   string    `json:"name"`
	SiteID                 *string   `json:"site_id,omitempty"`
	RemoteApprovalRequired *bool     `json:"remote_approval_required"`
	CreatedAt              time.Time `json:"created_at"`
}

// Client is the top of the org hierarchy (Client -> Site -> Agent).
type Client struct {
	ID                     string    `json:"id"`
	Name                   string    `json:"name"`
	RemoteApprovalRequired *bool     `json:"remote_approval_required"`
	CreatedAt              time.Time `json:"created_at"`
}

// Site belongs to a client and groups agents.
type Site struct {
	ID                     string    `json:"id"`
	ClientID               string    `json:"client_id"`
	Name                   string    `json:"name"`
	RemoteApprovalRequired *bool     `json:"remote_approval_required"`
	CreatedAt              time.Time `json:"created_at"`
}

// DeviceOperation is a request to move or delete several devices at once,
// written by the AI or an MCP client and carried out only when a person
// approves it. See migration 014 for why it exists.
type DeviceOperation struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"` // move | delete
	AgentIDs    []string        `json:"agent_ids"`
	SiteID      *string         `json:"site_id,omitempty"`
	GroupID     *string         `json:"group_id,omitempty"`
	Description string          `json:"description"`
	Status      string          `json:"status"` // awaiting_approval | approved | completed | failed | rejected
	ProposedBy  string          `json:"proposed_by"`
	DecidedBy   string          `json:"decided_by"`
	Result      json.RawMessage `json:"result"`
	CreatedAt   time.Time       `json:"created_at"`
	DecidedAt   *time.Time      `json:"decided_at,omitempty"`
}

const (
	DeviceOpMove   = "move"
	DeviceOpDelete = "delete"
)

// RemoteApprovalProposalAgent describes one target device inside an agent-scoped
// remote approval proposal so human reviewers can verify exact device identity,
// location, and current effective state before approving.
type RemoteApprovalProposalAgent struct {
	ID                      string `json:"id"`
	Hostname                string `json:"hostname"`
	SiteName                string `json:"site_name,omitempty"`
	EffectiveRemoteApproval bool   `json:"effective_remote_approval"`
	Missing                 bool   `json:"missing,omitempty"`
}

// RemoteApprovalProposal is a human-reviewed request (from built-in AI chat or
// an MCP client) to change remote access approval on a client, site,
// department (group), or set of devices. Nothing takes effect until an
// authorized person approves it in the console.
type RemoteApprovalProposal struct {
	ID               string                        `json:"id"`
	ScopeType        string                        `json:"scope_type"` // client | site | group | agent
	TargetID         *string                       `json:"target_id,omitempty"`
	TargetName       string                        `json:"target_name,omitempty"`
	CurrentRequired  *bool                         `json:"current_required,omitempty"`
	AncestorRequired bool                          `json:"ancestor_required,omitempty"`
	AffectedDevices  int                           `json:"affected_devices,omitempty"`
	LowerLevelOff    int                           `json:"lower_level_off,omitempty"`
	AgentIDs         []string                      `json:"agent_ids"`
	AgentNames       []string                      `json:"agent_names,omitempty"`
	Agents           []RemoteApprovalProposalAgent `json:"agents,omitempty"`
	Required         *bool                         `json:"required"` // true=required, false=not_required override, nil=inherit/off
	Reason           string                        `json:"reason"`
	Status           string                        `json:"status"` // awaiting_approval | approved | completed | failed | rejected
	ProposedBy       string                        `json:"proposed_by"`
	DecidedBy        string                        `json:"decided_by"`
	Result           json.RawMessage               `json:"result"`
	CreatedAt        time.Time                     `json:"created_at"`
	ExpiresAt        time.Time                     `json:"expires_at"`
	DecidedAt        *time.Time                    `json:"decided_at,omitempty"`
}

// Script is a reusable script in the library.
type Script struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Category    string    `json:"category"`
	Shell       string    `json:"shell"`
	Body        string    `json:"body"`
	DefaultArgs string    `json:"default_args"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	// Params are the values a caller may supply, each with a closed set of
	// accepted values. They reach the device as OPENRMM_PARAM_<NAME>
	// environment variables, never pasted into the body.
	Params []ScriptParam `json:"params"`
	// Variables are the names of script variables this script may read.
	// The values are not stored on the script; they are resolved for the
	// device at execution and are empty here.
	Variables []string `json:"variables"`
	// ContentHash identifies the exact script displayed for review. Computed on read.
	ContentHash string `json:"content_hash"`
	// The release for the AI to run this script without approval
	// (docs/23-ai-autonomy.md). It is bound to the hash of the shell, body and
	// parameters at release time: any edit to those revokes it.
	AIReleasedBy   *string    `json:"ai_released_by,omitempty"`
	AIReleasedAt   *time.Time `json:"ai_released_at,omitempty"`
	AIReleasedHash string     `json:"ai_released_hash,omitempty"`
	// AIReleased is computed: a release whose hash still matches the content.
	AIReleased bool `json:"ai_released"`
	// ProposedBy is set when AI Chat or MCP proposed the script ("ai:…",
	// "mcp:…"). Until ApprovedBy is set the script is Pending: it cannot run,
	// be scheduled or be released for AI autonomy.
	ProposedBy string `json:"proposed_by"`
	ApprovedBy string `json:"approved_by"`
	Pending    bool   `json:"pending"`
}

// ScriptParam declares one parameter of a library script. Kind "enum" accepts
// exactly one of Values; kind "pattern" accepts a value that Pattern matches in
// full (it is anchored on both ends by the server).
type ScriptParam struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Kind        string   `json:"kind"`
	Values      []string `json:"values,omitempty"`
	Pattern     string   `json:"pattern,omitempty"`
}

// ScriptCategory is a category as it actually exists: a name some scripts share.
// There is no category table — the name lives on each script — so a category is
// only ever reported alongside how many scripts keep it alive.
type ScriptCategory struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Policy bundles checks and tasks that are inherited by agents in scope.
type Policy struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// ProposedBy names the AI actor that authored this policy, empty when a
	// person did; ApprovedBy names the person who reviewed it. A policy carries
	// no schedule of its own, so unlike a task it is inert by construction — what
	// makes it dangerous is the tasks and checks attached to it, and those carry
	// their own flags and their own constraint.
	ProposedBy string `json:"proposed_by,omitempty"`
	ApprovedBy string `json:"approved_by,omitempty"`
	// Enabled is the policy's own switch. Switched off, the policy applies
	// nothing — none of its tasks, checks or server rules reach a device,
	// whatever each one's flag says. An AI proposal is created switched off,
	// complete with its scopes, tasks and checks, and the database refuses to
	// switch it on before a person reviewed it (see ActivatePolicy).
	Enabled bool `json:"enabled"`
	// Pending is an AI proposal nobody has reviewed yet (derived).
	Pending   bool      `json:"pending"`
	CreatedAt time.Time `json:"created_at"`
}

// PolicyAssignment binds a policy to a client, site, group, or agent.
type PolicyAssignment struct {
	ID        string `json:"id"`
	PolicyID  string `json:"policy_id"`
	ScopeType string `json:"scope_type"`
	ScopeID   string `json:"scope_id"`
	// OS and Role narrow the assignment to the devices of its scope that match
	// (TargetOS*, Role*); empty means any. See docs/10 and RFC #258.
	OS        string    `json:"os"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// Check is a monitoring definition owned by an agent or a policy.
type Check struct {
	ID string `json:"id"`
	// Attachments are where the check applies: any number of policies and
	// devices. None means it is not in use.
	Attachments []Attachment `json:"attachments"`
	// SingleAgentID and SinglePolicyID keep the fields of the one-owner API:
	// set when the check has exactly one attachment, and on create a
	// shorthand for it. Authorization never reads them; it reads Attachments.
	SingleAgentID  *string         `json:"agent_id,omitempty"`
	SinglePolicyID *string         `json:"policy_id,omitempty"`
	Type           string          `json:"type"`
	Name           string          `json:"name"`
	Config         json.RawMessage `json:"config"`
	WarnThreshold  *float64        `json:"warn_threshold,omitempty"`
	ErrThreshold   *float64        `json:"err_threshold,omitempty"`
	IntervalSec    int             `json:"interval_sec"`
	FailureCount   int             `json:"failure_count"`
	RecoveryCount  int             `json:"recovery_count"`
	Hysteresis     float64         `json:"hysteresis"`
	CooldownSec    int             `json:"cooldown_sec"`
	TimeoutSec     int             `json:"timeout_sec"`
	// TimeoutPolicy is how a missed deadline counts toward failure_count.
	// count (the default) records one failure; ignore leaves the streak alone.
	// A late result for a run that already timed out never adds a second one.
	TimeoutPolicy string          `json:"timeout_policy"`
	Enabled       bool            `json:"enabled"`
	ProposedBy    string          `json:"proposed_by,omitempty"`
	ApprovedBy    string          `json:"approved_by,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	Instances     []CheckInstance `json:"instances,omitempty"`
	Summary       *CheckSummary   `json:"summary,omitempty"`
}

// CheckResult is one execution of a check on an agent.
type CheckResult struct {
	ID          string    `json:"id"`
	CheckID     string    `json:"check_id"`
	AgentID     string    `json:"agent_id"`
	ExecutionID *string   `json:"execution_id,omitempty"`
	Status      string    `json:"status"`
	Value       *float64  `json:"value,omitempty"`
	Output      string    `json:"output"`
	RanAt       time.Time `json:"ran_at"`
	// TimedOut is the agent's word that it stopped this run at the check's
	// timeout. It decides how the run counts and is not stored.
	TimedOut bool `json:"-"`
}

// CheckExecution is one durably tracked dispatch. The execution id correlates
// server dispatch, the agent's persisted result, and the acknowledgement that
// lets the agent remove that result from its outbox.
type CheckExecution struct {
	ID           string     `json:"id"`
	CheckID      string     `json:"check_id"`
	AgentID      string     `json:"agent_id"`
	Status       string     `json:"status"`
	DispatchedAt time.Time  `json:"dispatched_at"`
	DeadlineAt   time.Time  `json:"deadline_at"`
	CompletedAt  *time.Time `json:"completed_at,omitempty"`
}

// CheckState is the current per-device state of a direct or policy check.
type CheckState struct {
	CheckID              string     `json:"check_id"`
	AgentID              string     `json:"agent_id"`
	Status               string     `json:"status"`
	ConsecutiveFailures  int        `json:"consecutive_failures"`
	ConsecutiveSuccesses int        `json:"consecutive_successes"`
	LastValue            *float64   `json:"last_value,omitempty"`
	LastOutput           string     `json:"last_output"`
	LastResultAt         *time.Time `json:"last_result_at,omitempty"`
	LastDispatchAt       *time.Time `json:"last_dispatch_at,omitempty"`
	ReconciledAt         *time.Time `json:"reconciled_at,omitempty"`
	LastTimedOut         bool       `json:"last_timed_out,omitempty"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

// CheckInstance makes a policy check honest in the UI: one definition can have
// many independently healthy or failing target devices.
type CheckInstance struct {
	AgentID      string     `json:"agent_id"`
	Hostname     string     `json:"hostname"`
	Status       string     `json:"status"`
	Value        *float64   `json:"value,omitempty"`
	Output       string     `json:"output"`
	LastResultAt *time.Time `json:"last_result_at,omitempty"`
}

type CheckSummary struct {
	Total   int `json:"total"`
	Unknown int `json:"unknown"`
	Passing int `json:"passing"`
	Warning int `json:"warning"`
	Failing int `json:"failing"`
}

// Task is scheduled automation owned by an agent or a policy.
type Task struct {
	ID string `json:"id"`
	// Attachments, SingleAgentID and SinglePolicyID are as on Check.
	Attachments    []Attachment `json:"attachments"`
	SingleAgentID  *string      `json:"agent_id,omitempty"`
	SinglePolicyID *string      `json:"policy_id,omitempty"`
	Name           string       `json:"name"`
	ScriptID       *string      `json:"script_id,omitempty"`
	Shell          string       `json:"shell"`
	Script         string       `json:"script"`
	ScheduleKind   string       `json:"schedule_kind"`
	IntervalSec    int          `json:"interval_sec"`
	RunAtMinute    int          `json:"run_at_minute"`
	DaysOfWeek     int          `json:"days_of_week"`   // weekly: bitmask, bit N = time.Weekday N (0=Sun)
	RunAtMinutes   []int        `json:"run_at_minutes"` // weekly: times of day, minutes since midnight in Timezone
	// Timezone is the IANA zone run_at_minute, run_at_minutes and the weekdays
	// are in, daylight saving included. A task created without one is UTC;
	// an edit that sends none keeps the zone it had.
	Timezone string `json:"timezone"`
	// TimeoutSec is the maximum execution time in seconds for each job this
	// task creates (5..86400, default 600).
	TimeoutSec int  `json:"timeout_sec"`
	Enabled    bool `json:"enabled"`
	// TriggerCheckIDs are the checks a task whose ScheduleKind is
	// ScheduleCheckFailure runs for. TriggerOnWarning also starts it on a
	// warning; TriggerCooldownSec is the least time between two runs for the
	// same check on the same device, and TriggerMaxRuns caps those runs in 24
	// hours. Other kinds leave them at their zero value and the defaults.
	TriggerCheckIDs    []string `json:"trigger_check_ids"`
	TriggerOnWarning   bool     `json:"trigger_on_warning"`
	TriggerCooldownSec int      `json:"trigger_cooldown_sec"`
	TriggerMaxRuns     int      `json:"trigger_max_runs"`
	// ProposedBy names the AI actor that authored this task, empty when a person
	// did. It is permanent provenance and survives review. ApprovedBy names the
	// person who released it. An unreviewed proposal cannot be enabled — the
	// scheduler selects WHERE enabled, so it never runs until someone looks.
	ProposedBy string    `json:"proposed_by,omitempty"`
	ApprovedBy string    `json:"approved_by,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// TaskCheckRun is the decision, once per task and alert, on running a task
// when its check failed on a device: started (with the job), limit, or failed.
// The check's name, type, status and output are as they were then.
type TaskCheckRun struct {
	ID          string    `json:"id"`
	TaskID      string    `json:"task_id"`
	CheckID     string    `json:"check_id"`
	AgentID     string    `json:"agent_id"`
	AlertID     string    `json:"alert_id"`
	JobID       *string   `json:"job_id,omitempty"`
	Outcome     string    `json:"outcome"`
	Detail      string    `json:"detail,omitempty"`
	CheckName   string    `json:"check_name"`
	CheckType   string    `json:"check_type"`
	CheckStatus string    `json:"check_status"`
	CheckOutput string    `json:"check_output"`
	CreatedAt   time.Time `json:"created_at"`
}

// Notification is one queued outbound message. It is a row rather than an
// in-process job so a server restart — which tends to happen exactly when
// things are going wrong — does not drop the alert nobody has read yet.
type Notification struct {
	DeliveryContext json.RawMessage `json:"-"`
	ID              string          `json:"id"`
	EventType       string          `json:"event_type"`
	AlertID         *string         `json:"alert_id,omitempty"`
	AgentID         *string         `json:"agent_id,omitempty"`
	UserID          *string         `json:"user_id,omitempty"`
	Recipient       string          `json:"recipient"`
	Subject         string          `json:"subject"`
	Body            string          `json:"body"`
	Attempts        int             `json:"attempts"`
	DedupeKey       string          `json:"dedupe_key,omitempty"`
	LeaseToken      *string         `json:"lease_token,omitempty"`
}

// Alert is a notification raised by a failing check/task or an offline agent.
type Alert struct {
	NotificationRouteSnapshot NotificationRouteSnapshot `json:"-"`
	ID                        string                    `json:"id"`
	AgentID                   *string                   `json:"agent_id,omitempty"`
	SourceType                string                    `json:"source_type"`
	SourceID                  *string                   `json:"source_id,omitempty"`
	ConditionKey              string                    `json:"condition_key"`
	AgentSnapshotID           *string                   `json:"agent_snapshot_id,omitempty"`
	AgentHostname             string                    `json:"agent_hostname"`
	SiteID                    *string                   `json:"site_id,omitempty"`
	ClientID                  *string                   `json:"client_id,omitempty"`
	GroupID                   *string                   `json:"group_id,omitempty"`
	Severity                  string                    `json:"severity"`
	Message                   string                    `json:"message"`
	Status                    string                    `json:"status"`
	CreatedAt                 time.Time                 `json:"created_at"`
	FirstSeenAt               time.Time                 `json:"first_seen_at"`
	LastSeenAt                time.Time                 `json:"last_seen_at"`
	UpdatedAt                 time.Time                 `json:"updated_at"`
	ResolvedAt                *time.Time                `json:"resolved_at,omitempty"`
	OccurrenceCount           int64                     `json:"occurrence_count"`
	ObservedValue             *float64                  `json:"observed_value,omitempty"`
	ThresholdValue            *float64                  `json:"threshold_value,omitempty"`
	Output                    string                    `json:"output"`
	Version                   int64                     `json:"version"`
	AckedAt                   *time.Time                `json:"acked_at,omitempty"`
	AckedBy                   string                    `json:"acked_by,omitempty"`
	ResolvedBy                string                    `json:"resolved_by,omitempty"`
	ResolutionKind            string                    `json:"resolution_kind,omitempty"`
	ResolutionNote            string                    `json:"resolution_note,omitempty"`
	ReopenedFrom              *string                   `json:"reopened_from,omitempty"`
	LastNotifiedAt            *time.Time                `json:"last_notified_at,omitempty"`
	NotificationPending       bool                      `json:"notification_pending,omitempty"`
	NotificationKind          string                    `json:"notification_kind,omitempty"`
	// LastObservationID is the identity of the observation that last changed this
	// alert. A caller that can be retried supplies one so the repeat is
	// recognised; it is bookkeeping, not something an API client should see.
	LastObservationID string     `json:"-"`
	NotificationSeq   int64      `json:"notification_seq,omitempty"`
	SilencedUntil     *time.Time `json:"silenced_until,omitempty"`
	SilencedBy        string     `json:"silenced_by,omitempty"`
	SilenceReason     string     `json:"silence_reason,omitempty"`
	// RuleID is the check or server rule that raised the alert; nil for a
	// fleet default (docs/24-alert-rules.md).
	RuleID *string `json:"rule_id,omitempty"`
	// AgentMonitoringScopeSince is the scope revision captured with the incident.
	AgentMonitoringScopeSince *time.Time `json:"-"`
}

type AlertEvent struct {
	ID            string          `json:"id"`
	AlertID       string          `json:"alert_id"`
	EventType     string          `json:"event_type"`
	Actor         string          `json:"actor"`
	Severity      *string         `json:"severity,omitempty"`
	Message       string          `json:"message"`
	ObservedValue *float64        `json:"observed_value,omitempty"`
	Metadata      json.RawMessage `json:"metadata"`
	CreatedAt     time.Time       `json:"created_at"`
}

type AlertSuppression struct {
	MonitoringScopeSince *time.Time `json:"-"`
	// Snapshot is what a check-scoped silence covers, captured before the
	// caller's scope is authorized and stored as captured. Server-side only.
	Snapshot   *SuppressionSnapshot `json:"-"`
	ID         string               `json:"id"`
	Kind       string               `json:"kind"`
	ScopeType  string               `json:"scope_type"`
	ScopeID    string               `json:"scope_id"`
	StartsAt   time.Time            `json:"starts_at"`
	EndsAt     time.Time            `json:"ends_at"`
	Reason     string               `json:"reason"`
	CreatedBy  string               `json:"created_by"`
	CreatedAt  time.Time            `json:"created_at"`
	CanceledAt *time.Time           `json:"canceled_at,omitempty"`
	CanceledBy string               `json:"canceled_by,omitempty"`
}

type AlertCounts struct {
	New        int `json:"new"`
	Acked      int `json:"acked"`
	Suppressed int `json:"suppressed"`
	Resolved   int `json:"resolved"`
	Open       int `json:"open"`
	Total      int `json:"total"`
}

// ===================== Patch management =====================

// Patch classifications + agent_patches statuses + reboot policy values.
const (
	PatchClassSecurity  = "security"
	PatchClassCritical  = "critical"
	PatchClassImportant = "important"
	PatchClassModerate  = "moderate"
	PatchClassOptional  = "optional"
	PatchClassOther     = "other"

	PatchStatusMissing    = "missing"
	PatchStatusApproved   = "approved"
	PatchStatusInstalling = "installing"
	PatchStatusInstalled  = "installed"
	PatchStatusFailed     = "failed"
	PatchStatusExcluded   = "excluded"

	RebootNever      = "never"
	RebootIfRequired = "if_required"
	RebootAlways     = "always"
)

// Patch is one distinct patch in the fleet-wide catalog.
type Patch struct {
	ID             string    `json:"id"`
	OS             string    `json:"os"`
	Identifier     string    `json:"identifier"`
	Title          string    `json:"title"`
	Classification string    `json:"classification"`
	KB             string    `json:"kb"`
	CVEs           []string  `json:"cves"`
	RebootRequired bool      `json:"reboot_required"`
	FirstSeen      time.Time `json:"first_seen"`
	LastSeen       time.Time `json:"last_seen"`
}

// AgentPatch is a patch's state on one device (joined with catalog fields for
// list endpoints).
type AgentPatch struct {
	AgentID        string     `json:"agent_id"`
	PatchID        string     `json:"patch_id"`
	Status         string     `json:"status"`
	AvailableVer   string     `json:"available_version"`
	DetectedAt     time.Time  `json:"detected_at"`
	InstalledAt    *time.Time `json:"installed_at,omitempty"`
	Error          string     `json:"error,omitempty"`
	Hostname       string     `json:"hostname,omitempty"`
	Identifier     string     `json:"identifier,omitempty"`
	Title          string     `json:"title,omitempty"`
	Classification string     `json:"classification,omitempty"`
	KB             string     `json:"kb,omitempty"`
	CVEs           []string   `json:"cves,omitempty"`
	RebootRequired bool       `json:"reboot_required,omitempty"`
}

// PatchPolicy bundles auto-approval, exclusions, a maintenance window and a
// reboot rule, assigned to a client/site/agent scope.
type PatchPolicy struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Enabled            bool     `json:"enabled"`
	AutoApprove        []string `json:"auto_approve"`
	AutoApproveAgeDays int      `json:"auto_approve_age_days"`
	Exclusions         []string `json:"exclusions"`
	WindowDays         []int    `json:"window_days"`
	WindowStartMin     int      `json:"window_start_min"`
	WindowEndMin       int      `json:"window_end_min"`
	// Timezone is the IANA zone the window's days and minutes are in. A
	// policy created without one is UTC; an edit that sends none keeps it.
	Timezone string `json:"timezone"`
	Reboot   string `json:"reboot"`
	// ProposedBy names the AI actor that proposed this patch policy ("ai:…",
	// "mcp:…"), empty when a person created it. An AI proposal is created
	// switched off and stays off until a person reviews and activates it;
	// Pending reports that it has not been reviewed yet.
	ProposedBy string    `json:"proposed_by,omitempty"`
	ApprovedBy string    `json:"approved_by,omitempty"`
	Pending    bool      `json:"pending"`
	CreatedAt  time.Time `json:"created_at"`
}

// PatchPolicyAssignment binds a patch policy to a scope.
type PatchPolicyAssignment struct {
	ID        string    `json:"id"`
	PolicyID  string    `json:"policy_id"`
	ScopeType string    `json:"scope_type"`
	ScopeID   string    `json:"scope_id"`
	OS        string    `json:"os"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// ComplianceRow is a per-device patch-compliance summary.
type ComplianceRow struct {
	AgentStatus            string          `json:"agent_status"`
	AgentID                string          `json:"agent_id"`
	Hostname               string          `json:"hostname"`
	Description            string          `json:"description"`
	OS                     string          `json:"os"`
	ClientID               string          `json:"client_id"`
	SiteID                 string          `json:"site_id"`
	GroupID                string          `json:"group_id"`
	Client                 string          `json:"client"`
	Site                   string          `json:"site"`
	Department             string          `json:"department"`
	MissingTotal           int             `json:"missing_total"`
	MissingSec             int             `json:"missing_security"`
	Approved               int             `json:"approved"`
	Failed                 int             `json:"failed"`
	RebootPending          bool            `json:"reboot_pending"`
	RebootStatus           string          `json:"reboot_status"`
	RebootReason           string          `json:"reboot_reason"`
	RebootCheckedAt        *time.Time      `json:"reboot_checked_at,omitempty"`
	RebootObservationFresh *bool           `json:"reboot_observation_fresh,omitempty"`
	RebootPendingSince     *time.Time      `json:"reboot_pending_since,omitempty"`
	RebootRequestedAt      *time.Time      `json:"reboot_requested_at,omitempty"`
	RebootObservedAt       *time.Time      `json:"reboot_observed_at,omitempty"`
	LastScan               *time.Time      `json:"last_scan,omitempty"`
	Status                 string          `json:"status"` // compliant|at_risk|critical|unknown
	ScanState              *PatchScanState `json:"scan_state,omitempty"`
}

// PatchScanState retains attempt outcomes separately from the last successful inventory.
type PatchScanState struct {
	RequestID           string     `json:"request_id,omitempty"`
	RefreshMetadata     bool       `json:"refresh_metadata"`
	Status              string     `json:"status"`
	LastAttempt         *time.Time `json:"last_attempt,omitempty"`
	Deadline            *time.Time `json:"deadline,omitempty"`
	LastSuccess         *time.Time `json:"last_success,omitempty"`
	LastMetadataRefresh *time.Time `json:"last_metadata_refresh,omitempty"`
	ScanMode            string     `json:"scan_mode"`
	ErrorCode           string     `json:"error_code,omitempty"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	Freshness           string     `json:"freshness"`
}

// PatchFreshness applies to the current report. An older verified refresh does
// not confer freshness on a subsequent cached or legacy report.
func PatchFreshness(s *PatchScanState, now time.Time) string {
	if s == nil {
		return "unknown"
	}
	if s.Status == "pending" && s.Deadline != nil && now.Before(*s.Deadline) {
		return "pending"
	}
	if s.Status != "succeeded" {
		return "unverified"
	}
	if s.LastSuccess == nil {
		return "unknown"
	}
	if now.Sub(*s.LastSuccess) > 24*time.Hour {
		return "stale"
	}
	if s.ScanMode == "native" {
		return "native"
	}
	if s.ScanMode == "refreshed" && s.LastMetadataRefresh != nil && s.LastMetadataRefresh.Equal(*s.LastSuccess) {
		return "verified"
	}
	return "unverified"
}
