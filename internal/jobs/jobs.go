// Package jobs orchestrates the job lifecycle: proposal -> approval -> dispatch
// -> result, with an audit trail at every state change.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/config"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
	"github.com/p1ngu/rmm/internal/scriptvars"
	"github.com/p1ngu/rmm/internal/store"
)

// Store is the persistence surface the job service needs. *store.Store satisfies
// it; tests use an in-memory fake. Defining it here (consumer side) keeps the
// service decoupled from the concrete DB and unit-testable without Postgres.
type Store interface {
	GetAgent(ctx context.Context, id string) (*models.Agent, error)
	CreateJob(ctx context.Context, j *models.Job) (*models.Job, error)
	GetJob(ctx context.Context, id string) (*models.Job, error)
	SetJobStatus(ctx context.Context, id, status string, approvedBy *string) error
	TransitionJobStatus(ctx context.Context, id, from, to string, actor *string) (bool, error)
	SetJobResult(ctx context.Context, id, status string, exitCode int, stdout, stderr string) error
	ListDispatchableJobs(ctx context.Context, agentID string) ([]models.Job, error)
	ListJobsByBatch(ctx context.Context, batchID string) ([]models.Job, error)
	ClientForAgents(ctx context.Context, agentIDs []string) (map[string]string, error)
	AgentVersions(ctx context.Context, agentIDs []string) (map[string]store.AgentVersionInfo, error)
	AddAudit(ctx context.Context, actor, action, target string, detail []byte) error
}

// Sender pushes a frame to a connected agent, reporting whether it was online.
// *hub.Hub satisfies it.
type Sender interface {
	Send(agentID string, msg []byte) bool
}

// Notifier queues an operator email for a failed job. Declared here as a narrow
// consumer-side interface for the same reason as Store: the job service should
// not grow a dependency on the mail stack to report one event.
type Notifier interface {
	QueueJobFailed(ctx context.Context, agentID, hostname, jobID, description string)
}

// AutonomyStore is what jobs the AI starts without approval need beyond Store
// (docs/23-ai-autonomy.md). *store.Store satisfies it; a store without it
// refuses autonomous jobs rather than running them unlimited.
type AutonomyStore interface {
	CreateAutonomousJob(ctx context.Context, j *models.Job, limits store.AutonomyLimits) (*models.Job, error)
	RecordAIScriptOutcome(ctx context.Context, id string, success bool, limit int) (bool, error)
	GetScript(ctx context.Context, id string) (*models.Script, error)
	WithAutonomousDispatch(ctx context.Context, j *models.Job, releaseHash string, send func() bool, scopeRevision ...time.Time) (bool, error)
}

// ReleaseNotifier tells people when a script's release for the AI was
// withdrawn after repeated failures. Optional, like Notifier.
type ReleaseNotifier interface {
	QueueAIReleaseRevoked(ctx context.Context, agentID, hostname, scriptID, scriptName string, failures int)
}

// ReleaseFailureLimit is how many autonomous runs of a released script may fail
// in a row before its release is withdrawn.
const ReleaseFailureLimit = 3

// Service coordinates jobs across the store and the live-agent hub.
type Service struct {
	store    Store
	hub      Sender
	notifier Notifier
	cfg      *config.Config
}

// checkRunStore is implemented by the PostgreSQL store, for tasks that run on
// check failure.
type checkRunStore interface {
	CreateJobForCheckRun(ctx context.Context, j *models.Job, runID string) (*models.Job, error)
	CheckRunForJob(ctx context.Context, jobID string) (*models.TaskCheckRun, error)
}

// scriptVariableStore is implemented by the PostgreSQL store. Fakes used by
// unit tests are not, and then a job carries no variables.
type scriptVariableStore interface {
	ScriptVariableScopeRevision(ctx context.Context, agentID string) (time.Time, error)
	WithScriptVariablesDispatch(ctx context.Context, agentID string, revision time.Time, send func() bool) (bool, error)
	ResolveScriptVariables(ctx context.Context, cfg *config.Config, agentID string, names []string) (map[string]string, []string, error)
	SaveJobRedactions(ctx context.Context, cfg *config.Config, jobID string, secrets []string) error
	JobRedactions(ctx context.Context, jobID string) (string, error)
}

// New builds a job service.
func New(s Store, h Sender) *Service {
	return &Service{store: s, hub: h}
}

// WithNotifier enables email on job failure. Optional: with no notifier the
// service behaves exactly as before, so mail is additive to job handling rather
// than something the lifecycle depends on.
func (s *Service) WithNotifier(n Notifier) *Service {
	s.notifier = n
	return s
}

// WithSettings enables script-variable resolution and output redaction.
func (s *Service) WithSettings(cfg *config.Config) *Service {
	s.cfg = cfg
	return s
}

// agentCanRunShell refuses a shell the target agent is too old to execute.
//
// Checked before the job exists rather than left to the agent, which answers
// "unsupported shell" only after dispatch — so the operator waits for a result
// to learn something the server already knew. The message names the version to
// install, because "not supported" without a remedy is a dead end.
func agentCanRunShell(a *models.Agent, shell string) error {
	minimum := models.MinAgentVersionFor(shell)
	if minimum == "" || models.AgentVersionAtLeast(a.Version, minimum) {
		return nil
	}
	reported := a.Version
	if strings.TrimSpace(reported) == "" {
		reported = "unknown"
	}
	return fmt.Errorf("%s runs %s scripts only from agent %s or later; it reports %s",
		a.Hostname, shell, minimum, reported)
}

// agentAcceptsAutonomy refuses a device too old for device queries or for a
// script's parameters. An older agent would answer a query with "unsupported
// shell", and would run a parameterised script without its parameters.
func agentAcceptsAutonomy(a *models.Agent) error {
	if models.AgentVersionAtLeast(a.Version, models.MinAgentVersionAutonomy) {
		return nil
	}
	reported := a.Version
	if strings.TrimSpace(reported) == "" {
		reported = "unknown"
	}
	return fmt.Errorf("%s runs device queries and parameterised scripts only from agent %s or later; it reports %s",
		a.Hostname, models.MinAgentVersionAutonomy, reported)
}

// heldForAgentUpdate reports whether a sandboxed script must wait for this
// agent to be updated: an agent that predates execution_mode ignores the field
// and would run the script with full rights (RFC #349). The job is held, not
// failed (see dispatch); elevated scripts are unaffected, they have always run
// the same way.
func heldForAgentUpdate(a *models.Agent, mode string) bool {
	return models.StoredExecutionMode(mode) == models.ExecSandboxed && !models.AgentReadsExecutionMode(a.Version)
}

// agentCanRunAutonomously refuses a sandboxed autonomous run on an agent older
// than 0.15.0. Autonomous jobs run now or never, so unlike an approved job they
// cannot wait for the device to be updated.
func agentCanRunAutonomously(a *models.Agent, mode string) error {
	if !heldForAgentUpdate(a, mode) {
		return nil
	}
	reported := a.Version
	if strings.TrimSpace(reported) == "" {
		reported = "unknown"
	}
	return fmt.Errorf("%s runs sandboxed scripts only from agent %s or later (it reports %s); update the agent",
		a.Hostname, models.MinAgentVersionExecutionMode, reported)
}

// usableAgent loads a job's target and refuses a revoked one.
func (s *Service) usableAgent(ctx context.Context, agentID string) (*models.Agent, error) {
	a, err := s.store.GetAgent(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("agent: %w", err)
	}
	if a.Status == models.AgentRevoked {
		return nil, fmt.Errorf("agent is revoked")
	}
	return a, nil
}

// ProposeQuery creates an approval-gated device query: what the AI does when
// the caller's role does not allow it to query on its own. Once approved it
// runs exactly like an autonomous one.
func (s *Service) ProposeQuery(ctx context.Context, agentID string, req protocol.DeviceQueryRequest, description, createdBy string) (*models.Job, error) {
	a, err := s.usableAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if err := agentAcceptsAutonomy(a); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	j, err := s.store.CreateJob(ctx, &models.Job{
		AgentID: agentID, Type: models.JobDeviceQuery, Description: description, Script: string(raw),
		ExecutionMode: models.ExecSandboxed, // built-in read-only code, no script runs
		Status:        models.JobAwaitingApproval, RequiresApproval: true, CreatedBy: createdBy,
	})
	if err != nil {
		return nil, err
	}
	s.audit(ctx, createdBy, "job.propose", j.ID, map[string]any{"agent": agentID, "host": a.Hostname, "query": req.Query, "requires_approval": true})
	return s.store.GetJob(ctx, j.ID)
}

func resolveJobTimeout(timeoutSec []int) (int, error) {
	if len(timeoutSec) == 0 {
		return models.DefaultJobTimeoutSec, nil
	}
	return models.NormalizeJobTimeout(timeoutSec[0])
}

// resolveExecutionMode validates the mode a caller asked for. Empty means the
// caller named none, which is sandboxed: full rights are never the result of an
// omission.
func resolveExecutionMode(mode string) (string, error) {
	if mode == "" {
		return models.DefaultExecutionMode, nil
	}
	return models.NormalizeExecutionMode(mode)
}

// ProposeScriptWithParams creates an approval-gated run of a library script
// with declared parameters: what the AI does with a released script when its
// role may not run releases on its own.
func (s *Service) ProposeScriptWithParams(ctx context.Context, agentID string, sc *models.Script, params map[string]string, description, createdBy string, timeoutSec ...int) (*models.Job, error) {
	return s.RunScriptWithParams(ctx, agentID, sc, params, description, createdBy, true, timeoutSec...)
}

// attachScriptSignature snapshots a signed library script's Ed25519 signature
// and signed input declarations onto j so endpoints enforcing local signing
// policies can verify the job without trusting the server. The signature is
// attached only when the script's signature is current and matches the exact
// shell, body, and effective execution_mode of the job (for example, a
// sandboxed task running an elevated script lowers the mode and therefore does
// not carry the elevated signature).
func attachScriptSignature(j *models.Job, sc *models.Script) {
	if j == nil || sc == nil || !sc.SignatureCurrent() {
		return
	}
	if j.Shell != sc.Shell || j.Script != sc.Body {
		return
	}
	if models.StoredExecutionMode(j.ExecutionMode) != models.StoredExecutionMode(sc.ExecutionMode) {
		return
	}
	payload, err := sc.SigningPayload()
	if err != nil {
		return
	}
	j.ScriptSignature = sc.Signature
	j.ScriptParamDefs = payload.Params
	j.ScriptVarNames = payload.Variables
}

// RunScriptWithParams creates a run of a library script with declared
// parameters and/or script variables. With requireApproval false it is sent at
// once, as an ad hoc job that skips approval is: the API passes false only for a
// person it lets skip approval (the instance allows it and they hold jobs.manage
// and settings.manage); the AI's tools always pass true.
func (s *Service) RunScriptWithParams(ctx context.Context, agentID string, sc *models.Script, params map[string]string, description, createdBy string, requireApproval bool, timeoutSec ...int) (*models.Job, error) {
	timeout, err := resolveJobTimeout(timeoutSec)
	if err != nil {
		return nil, err
	}
	if sc == nil {
		return nil, fmt.Errorf("script required")
	}
	if sc.Pending {
		return nil, ErrScriptPending
	}
	if !models.SupportedShell(sc.Shell) {
		return nil, fmt.Errorf("unsupported shell %q", sc.Shell)
	}
	a, err := s.usableAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if err := agentCanRunShell(a, sc.Shell); err != nil {
		return nil, err
	}
	if len(params) > 0 {
		if err := agentAcceptsAutonomy(a); err != nil {
			return nil, err
		}
	}
	if err := s.checkScriptVars(a, sc); err != nil {
		return nil, err
	}
	if len(sc.Variables) > 0 {
		if _, _, err := s.resolveScriptVars(ctx, a.ID, sc.Variables); err != nil {
			return nil, err
		}
	}
	scriptID := sc.ID
	status := models.JobAwaitingApproval
	if !requireApproval {
		status = models.JobPending
	}
	candidate := &models.Job{
		AgentID: agentID, Type: models.JobRunScript, Description: description, Shell: sc.Shell, Script: sc.Body,
		TimeoutSec: timeout, Status: status, RequiresApproval: requireApproval, CreatedBy: createdBy,
		ScriptID: &scriptID, Params: params, Variables: sc.Variables, ExecutionMode: sc.ExecutionMode,
	}
	attachScriptSignature(candidate, sc)
	j, err := s.store.CreateJob(ctx, candidate)
	if err != nil {
		return nil, err
	}
	s.audit(ctx, createdBy, "job.propose", j.ID, map[string]any{"agent": agentID, "host": a.Hostname, "shell": sc.Shell, "script_id": sc.ID, "timeout_sec": timeout, "execution_mode": j.ExecutionMode, "requires_approval": requireApproval})
	if !requireApproval {
		s.dispatch(ctx, j)
	}
	return s.store.GetJob(ctx, j.ID)
}

// StartAutonomous creates and dispatches a job the AI runs without approval at
// the time: a device query its creator's role allows, or a script an
// administrator released (docs/23-ai-autonomy.md). basis is recorded as the
// job's approver and in the audit trail, so the device history says why it ran.
//
// The caller has already checked the permission, the scope and, for a script,
// the release. This re-checks the device and applies limits atomically.
func (s *Service) StartAutonomous(ctx context.Context, j *models.Job, basis, releaseHash string, limits store.AutonomyLimits) (*models.Job, error) {
	as, ok := s.store.(AutonomyStore)
	if !ok {
		return nil, fmt.Errorf("autonomous jobs are not available")
	}
	a, err := s.usableAgent(ctx, j.AgentID)
	if err != nil {
		return nil, err
	}
	if err := agentAcceptsAutonomy(a); err != nil {
		return nil, err
	}
	switch j.Autonomy {
	case models.AutonomyQuery:
		if j.Type != models.JobDeviceQuery {
			return nil, fmt.Errorf("an autonomous query must be a device query")
		}
	case models.AutonomyPreapproved:
		if j.Type != models.JobRunScript || j.ScriptID == nil {
			return nil, fmt.Errorf("a pre-approved action must run a library script")
		}
		if err := agentCanRunShell(a, j.Shell); err != nil {
			return nil, err
		}
		if err := agentCanRunAutonomously(a, j.ExecutionMode); err != nil {
			return nil, err
		}
		if len(j.Variables) > 0 {
			if err := s.checkScriptVars(a, &models.Script{Shell: j.Shell, Variables: j.Variables}); err != nil {
				return nil, err
			}
			if _, _, err := s.resolveScriptVars(ctx, a.ID, j.Variables); err != nil {
				return nil, err
			}
		}
	default:
		return nil, fmt.Errorf("unknown autonomy %q", j.Autonomy)
	}
	timeout, err := models.NormalizeJobTimeout(j.TimeoutSec)
	if err != nil {
		return nil, err
	}
	if timeout > models.MaxAutonomousJobTimeoutSec {
		return nil, fmt.Errorf("autonomous jobs may not exceed %d seconds", models.MaxAutonomousJobTimeoutSec)
	}
	j.TimeoutSec = timeout
	j.Status = models.JobPending
	j.RequiresApproval = false
	j.ApprovedBy = &basis
	created, err := as.CreateAutonomousJob(ctx, j, limits)
	if err != nil {
		return nil, err
	}
	detail := map[string]any{"agent": created.AgentID, "host": a.Hostname, "autonomy": created.Autonomy, "basis": basis, "timeout_sec": created.TimeoutSec}
	if created.Type == models.JobRunScript {
		detail["execution_mode"] = created.ExecutionMode
	}
	if created.ScriptID != nil {
		detail["script_id"] = *created.ScriptID
	}
	if len(created.Params) > 0 {
		detail["params"] = created.Params
	}
	if created.Type == models.JobDeviceQuery {
		var req protocol.DeviceQueryRequest
		if json.Unmarshal([]byte(created.Script), &req) == nil {
			detail["query"] = req.Query
			if len(req.Params) > 0 {
				detail["params"] = req.Params
			}
		}
	}
	s.audit(ctx, created.CreatedBy, "job.autonomous", created.ID, detail)
	// An autonomous job runs now or not at all. Left pending for a device that
	// is offline, it would run whenever the device came back — after autonomy
	// was paused, or the release withdrawn, perhaps hours later.
	msg := protocol.JobMsg{
		JobID:           created.ID,
		Type:            created.Type,
		Shell:           created.Shell,
		Script:          created.Script,
		TimeoutSec:      created.TimeoutSec,
		Params:          created.Params,
		ExecutionMode:   created.ExecutionMode,
		ScriptSignature: created.ScriptSignature,
		ScriptParamDefs: created.ScriptParamDefs,
		ScriptVarNames:  created.ScriptVarNames,
		ExpiresAt:       time.Now().Add(AutonomousDispatchWindow),
	}
	if created.ScriptID != nil {
		msg.ScriptID = *created.ScriptID
	}
	revision, err := s.attachVars(ctx, &msg, created)
	if err != nil {
		_ = s.store.SetJobResult(ctx, created.ID, models.JobFailed, 2, "", err.Error())
		return nil, err
	}
	frame, _ := encode(protocol.MsgJob, msg)
	sent, dispatchErr := as.WithAutonomousDispatch(ctx, created, releaseHash, func() bool { return s.hub.Send(created.AgentID, frame) }, revision)
	if dispatchErr != nil {
		_ = s.store.SetJobResult(ctx, created.ID, models.JobFailed, -1, "", "autonomous dispatch authorization was withdrawn")
		return nil, dispatchErr
	}
	if !sent {
		_ = s.store.SetJobResult(ctx, created.ID, models.JobFailed, -1, "",
			"the device was offline: an action that runs without approval does not wait for it to come back")
		return s.store.GetJob(ctx, created.ID)
	}
	_ = s.store.SetJobStatus(ctx, created.ID, models.JobSent, nil)
	return s.store.GetJob(ctx, created.ID)
}

// AutonomousDispatchWindow bounds the time between dispatch and starting on
// the endpoint. Autonomous jobs are never redelivered on reconnect.
const AutonomousDispatchWindow = 30 * time.Second

// Propose creates a job. If requireApproval is true the job lands in
// awaiting_approval and is NOT dispatched until a human approves it.
func (s *Service) Propose(ctx context.Context, agentID, shell, script, description, createdBy string, requireApproval bool, mode string, timeoutSec ...int) (*models.Job, error) {
	timeout, err := resolveJobTimeout(timeoutSec)
	if err != nil {
		return nil, err
	}
	if mode, err = resolveExecutionMode(mode); err != nil {
		return nil, err
	}
	if !models.SupportedShell(shell) {
		return nil, fmt.Errorf("unsupported shell %q", shell)
	}
	a, err := s.store.GetAgent(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("agent: %w", err)
	}
	if a.Status == models.AgentRevoked {
		return nil, fmt.Errorf("agent is revoked")
	}
	if err := agentCanRunShell(a, shell); err != nil {
		return nil, err
	}
	status := models.JobAwaitingApproval
	if !requireApproval {
		status = models.JobPending
	}
	j := &models.Job{
		AgentID:          agentID,
		Type:             models.JobRunScript,
		Description:      description,
		Shell:            shell,
		Script:           script,
		TimeoutSec:       timeout,
		ExecutionMode:    mode,
		Status:           status,
		RequiresApproval: requireApproval,
		CreatedBy:        createdBy,
	}
	j, err = s.store.CreateJob(ctx, j)
	if err != nil {
		return nil, err
	}
	s.audit(ctx, createdBy, "job.propose", j.ID, map[string]any{"agent": agentID, "host": s.hostname(ctx, agentID), "shell": shell, "timeout_sec": timeout, "execution_mode": mode, "requires_approval": requireApproval})
	if !requireApproval {
		s.dispatch(ctx, j)
	}
	return s.store.GetJob(ctx, j.ID)
}

// ProposeWithVariables creates an ad hoc job that receives the named script
// variables at dispatch, resolved for its device like a library run's. The API
// calls it only for a caller who could bind the same names to a saved script
// (scripts.manage, scripts.variables, unrestricted) and has already normalised
// them against the definitions. It waits for approval — the approver reads the
// script and the names it receives — unless requireApproval is false, which the
// API passes only for a person it lets skip approval.
func (s *Service) ProposeWithVariables(ctx context.Context, agentID, shell, script, description, createdBy string, variables []string, requireApproval bool, mode string, timeoutSec ...int) (*models.Job, error) {
	if len(variables) == 0 {
		return s.Propose(ctx, agentID, shell, script, description, createdBy, requireApproval, mode, timeoutSec...)
	}
	timeout, err := resolveJobTimeout(timeoutSec)
	if err != nil {
		return nil, err
	}
	if mode, err = resolveExecutionMode(mode); err != nil {
		return nil, err
	}
	if !models.SupportedShell(shell) {
		return nil, fmt.Errorf("unsupported shell %q", shell)
	}
	a, err := s.usableAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if err := agentCanRunShell(a, shell); err != nil {
		return nil, err
	}
	// The agent must read the vars field, and every name must resolve for this
	// device now, so a job that could only fail at dispatch is refused here.
	if err := s.checkScriptVars(a, &models.Script{Shell: shell, Variables: variables}); err != nil {
		return nil, err
	}
	if _, _, err := s.resolveScriptVars(ctx, a.ID, variables); err != nil {
		return nil, err
	}
	status := models.JobAwaitingApproval
	if !requireApproval {
		status = models.JobPending
	}
	j, err := s.store.CreateJob(ctx, &models.Job{
		AgentID: agentID, Type: models.JobRunScript, Description: description, Shell: shell, Script: script,
		TimeoutSec: timeout, Status: status, RequiresApproval: requireApproval, CreatedBy: createdBy, Variables: variables, ExecutionMode: mode,
	})
	if err != nil {
		return nil, err
	}
	s.audit(ctx, createdBy, "job.propose", j.ID, map[string]any{"agent": agentID, "host": a.Hostname, "shell": shell, "timeout_sec": timeout, "execution_mode": mode, "variables": variables, "requires_approval": requireApproval})
	if !requireApproval {
		s.dispatch(ctx, j)
	}
	return s.store.GetJob(ctx, j.ID)
}

// RunAutomated creates a pre-approved job (from a scheduled task or trusted
// automation) and dispatches it immediately. No human approval — use only for
// admin-defined automation, never for AI-authored scripts.
// ErrScriptPending refuses to run a library script AI Chat or MCP proposed and
// nobody approved: a scheduled task or a run must not reach it first.
var ErrScriptPending = errors.New("the library script is a proposal awaiting review; approve it first")

func (s *Service) RunAutomated(ctx context.Context, agentID, shell, script, description string, taskID *string, mode string, library ...*models.Script) (*models.Job, error) {
	return s.RunAutomatedWithTimeout(ctx, agentID, shell, script, description, taskID, models.DefaultJobTimeoutSec, mode, library...)
}

// RunAutomatedWithTimeout is RunAutomated with an explicit per-job execution
// timeout (normalized against 5..86400s, defaulting to 600s when 0).
func (s *Service) RunAutomatedWithTimeout(ctx context.Context, agentID, shell, script, description string, taskID *string, timeoutSec int, mode string, library ...*models.Script) (*models.Job, error) {
	return s.runAutomated(ctx, agentID, shell, script, description, taskID, timeoutSec, mode, firstScript(library), "")
}

// RunForCheckRun is RunAutomatedWithTimeout for a task that runs on check
// failure: the job is linked to its run before it is sent, so its dispatch
// carries the check's RMM_CHECK_* variables.
func (s *Service) RunForCheckRun(ctx context.Context, agentID, shell, script, description string, taskID *string, timeoutSec int, mode string, library *models.Script, runID string) (*models.Job, error) {
	if runID == "" {
		return nil, fmt.Errorf("check run is required")
	}
	if _, ok := s.store.(checkRunStore); !ok {
		return nil, fmt.Errorf("check runs are not available")
	}
	return s.runAutomated(ctx, agentID, shell, script, description, taskID, timeoutSec, mode, library, runID)
}

func firstScript(library []*models.Script) *models.Script {
	if len(library) > 0 {
		return library[0]
	}
	return nil
}

// runAutomated starts a job for a scheduled task. mode is the task's own
// execution mode; when the task runs a library script, the less privileged of
// the two applies, so a task is elevated only when both the task and the script
// were reviewed as elevated.
func (s *Service) runAutomated(ctx context.Context, agentID, shell, script, description string, taskID *string, timeoutSec int, mode string, library *models.Script, checkRunID string) (*models.Job, error) {
	timeout, err := models.NormalizeJobTimeout(timeoutSec)
	if err != nil {
		return nil, err
	}
	if mode, err = resolveExecutionMode(mode); err != nil {
		return nil, err
	}
	if library != nil {
		mode = models.LeastPrivileged(mode, library.ExecutionMode)
	}
	if library != nil && library.Pending {
		return nil, ErrScriptPending
	}
	if !models.SupportedShell(shell) {
		return nil, fmt.Errorf("unsupported shell %q", shell)
	}
	a, err := s.store.GetAgent(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("agent: %w", err)
	}
	if a.Status == models.AgentRevoked {
		return nil, fmt.Errorf("agent is revoked")
	}
	if err := agentCanRunShell(a, shell); err != nil {
		return nil, err
	}
	j := &models.Job{
		AgentID:          agentID,
		Type:             models.JobRunScript,
		Description:      description,
		Shell:            shell,
		Script:           script,
		TimeoutSec:       timeout,
		ExecutionMode:    mode,
		Status:           models.JobPending,
		RequiresApproval: false,
		CreatedBy:        "scheduler",
		TaskID:           taskID,
	}
	if library != nil {
		sc := library
		if len(sc.Params) > 0 {
			return nil, fmt.Errorf("scheduled library scripts cannot require interactive parameters")
		}
		if err := s.checkScriptVars(a, sc); err != nil {
			return nil, err
		}
		j.ScriptID = &sc.ID
		j.Variables = sc.Variables
		attachScriptSignature(j, sc)
	}
	var created *models.Job
	if checkRunID != "" {
		j.RequiresCheckVars = true
		// Create and link the job in one transaction so DispatchPending can
		// never observe an unlinked pending check-failure job on reconnect.
		created, err = s.store.(checkRunStore).CreateJobForCheckRun(ctx, j, checkRunID)
		if err != nil {
			return nil, fmt.Errorf("create and link job for check run: %w", err)
		}
	} else {
		created, err = s.store.CreateJob(ctx, j)
		if err != nil {
			return nil, err
		}
	}
	j = created
	detail := map[string]any{"agent": agentID, "host": s.hostname(ctx, agentID), "task": taskID, "shell": shell, "timeout_sec": timeout, "execution_mode": mode}
	if checkRunID != "" {
		detail["check_run"] = checkRunID
	}
	s.audit(ctx, "scheduler", "job.automated", j.ID, detail)
	s.dispatch(ctx, j)
	if latest, err := s.store.GetJob(ctx, j.ID); err == nil {
		return latest, nil
	}
	// Never return an error after dispatch already sent the job; doing so
	// would let the caller mark an executing run as failed.
	return j, nil
}

// Approve transitions an awaiting_approval job to pending and dispatches it.
func (s *Service) Approve(ctx context.Context, jobID, approver string) (*models.Job, error) {
	j, err := s.store.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if j.Status != models.JobAwaitingApproval {
		return nil, fmt.Errorf("job is %s, cannot approve", j.Status)
	}
	// The check above is for the message; this conditional write is the guard.
	// A reject landing between the two must win, not be overwritten.
	if err := s.decide(ctx, jobID, models.JobPending, approver, "approve"); err != nil {
		return nil, err
	}
	approval := map[string]any{"agent": j.AgentID, "host": s.hostname(ctx, j.AgentID)}
	if j.Type == models.JobRunScript {
		// What the approver agreed to, on the record: an elevated script is
		// the one a reviewer must have seen flagged.
		approval["execution_mode"] = j.ExecutionMode
	}
	s.audit(ctx, approver, "job.approve", jobID, approval)
	j, _ = s.store.GetJob(ctx, jobID)
	s.dispatch(ctx, j)
	return s.store.GetJob(ctx, jobID)
}

// Reject declines a proposed job.
func (s *Service) Reject(ctx context.Context, jobID, actor string) (*models.Job, error) {
	j, err := s.store.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if j.Status != models.JobAwaitingApproval {
		return nil, fmt.Errorf("job is %s, cannot reject", j.Status)
	}
	if err := s.decide(ctx, jobID, models.JobRejected, actor, "reject"); err != nil {
		return nil, err
	}
	s.audit(ctx, actor, "job.reject", jobID, map[string]any{"agent": j.AgentID, "host": s.hostname(ctx, j.AgentID)})
	return s.store.GetJob(ctx, jobID)
}

// decide records an approval decision only while the job still awaits one.
func (s *Service) decide(ctx context.Context, jobID, to, actor, verb string) error {
	ok, err := s.store.TransitionJobStatus(ctx, jobID, models.JobAwaitingApproval, to, &actor)
	if err != nil {
		return err
	}
	if !ok {
		status := "no longer awaiting approval"
		if j, err := s.store.GetJob(ctx, jobID); err == nil {
			status = j.Status
		}
		return fmt.Errorf("job is %s, cannot %s", status, verb)
	}
	return nil
}

// checkFleetCanRunShell refuses the deployment if any target is too old for the
// shell, naming the devices rather than a count: "3 devices are outdated" sends
// an operator hunting through a selection of two hundred.
func (s *Service) checkFleetCanRunShell(ctx context.Context, agentIDs []string, shell string) error {
	minimum := models.MinAgentVersionFor(shell)
	if minimum == "" || len(agentIDs) == 0 {
		return nil
	}
	versions, err := s.store.AgentVersions(ctx, agentIDs)
	if err != nil {
		return err
	}
	var outdated []string
	for _, id := range agentIDs {
		info, known := versions[id]
		if !known || !models.AgentVersionAtLeast(info.Version, minimum) {
			label := id
			if known && info.Hostname != "" {
				label = info.Hostname
			}
			reported := "unknown"
			if known && strings.TrimSpace(info.Version) != "" {
				reported = info.Version
			}
			outdated = append(outdated, label+" ("+reported+")")
		}
	}
	if len(outdated) == 0 {
		return nil
	}
	shown := outdated
	suffix := ""
	// A deployment can target hundreds; an error listing all of them is not read.
	if len(shown) > 10 {
		shown, suffix = shown[:10], fmt.Sprintf(" and %d more", len(outdated)-10)
	}
	return fmt.Errorf("%s scripts need agent %s or later: update %s%s",
		shell, minimum, strings.Join(shown, ", "), suffix)
}

// ProposeBatch creates one approval-gated job per agent, all sharing a fresh
// batch_id, for a bulk/mass deployment. Nothing is dispatched until the batch is
// approved (ApproveBatch) — the same human-in-the-loop guardrail, once for many.
func (s *Service) ProposeBatch(ctx context.Context, agentIDs []string, shell, script, description, createdBy string, mode string, timeoutSec ...int) ([]models.Job, string, error) {
	timeout, err := resolveJobTimeout(timeoutSec)
	if err != nil {
		return nil, "", err
	}
	if mode, err = resolveExecutionMode(mode); err != nil {
		return nil, "", err
	}
	if !models.SupportedShell(shell) {
		return nil, "", fmt.Errorf("unsupported shell %q", shell)
	}
	return s.proposeBatchJobs(ctx, agentIDs, models.Job{Type: models.JobRunScript, Description: description, Shell: shell, Script: script, TimeoutSec: timeout, ExecutionMode: mode}, createdBy)
}

// proposeBatchJobs creates one approval-gated copy of tmpl per agent, all
// sharing a fresh batch_id.
func (s *Service) proposeBatchJobs(ctx context.Context, agentIDs []string, tmpl models.Job, createdBy string) ([]models.Job, string, error) {
	timeout, err := models.NormalizeJobTimeout(tmpl.TimeoutSec)
	if err != nil {
		return nil, "", err
	}
	tmpl.TimeoutSec = timeout
	batchID := uuid.NewString()
	out := make([]models.Job, 0, len(agentIDs))
	for _, agentID := range agentIDs {
		j := tmpl
		j.AgentID = agentID
		j.Status = models.JobAwaitingApproval
		j.RequiresApproval = true
		j.CreatedBy = createdBy
		j.BatchID = &batchID
		created, err := s.store.CreateJob(ctx, &j)
		if err != nil {
			return nil, "", err
		}
		out = append(out, *created)
	}
	detail := map[string]any{"agents": len(out), "shell": tmpl.Shell, "timeout_sec": tmpl.TimeoutSec, "execution_mode": tmpl.ExecutionMode}
	if tmpl.ScriptID != nil {
		detail["script_id"] = *tmpl.ScriptID
	}
	s.audit(ctx, createdBy, "job.batch.propose", batchID, detail)
	return out, batchID, nil
}

// BatchInfo describes one per-company batch produced by ProposeBulk.
type BatchInfo struct {
	ClientID string   `json:"client_id,omitempty"`
	BatchID  string   `json:"batch_id"`
	JobIDs   []string `json:"job_ids"`
}

// ProposeBulk is the single engine for mass deployment: it splits the target
// agents BY COMPANY (a deployment never spans companies) and creates one
// approval-gated batch per company. Agents with no company (no site) form their
// own batch. Callers pass already-resolved + access-scoped agent ids. Shared by
// the REST /jobs/bulk handler and the AI propose_bulk_deploy tool.
func (s *Service) ProposeBulk(ctx context.Context, agentIDs []string, shell, script, description, createdBy string, mode string, timeoutSec ...int) ([]BatchInfo, error) {
	timeout, err := resolveJobTimeout(timeoutSec)
	if err != nil {
		return nil, err
	}
	if mode, err = resolveExecutionMode(mode); err != nil {
		return nil, err
	}
	// Checked for the whole target set before anything is created, and the whole
	// deployment is refused if any device is too old. Creating the compatible
	// jobs and dropping the rest would leave a half-targeted deployment behind
	// an approval the operator granted for a different set of machines — so the
	// answer names the devices to update, and they decide whether to update them
	// or narrow the selection.
	if err := s.checkFleetCanRunShell(ctx, agentIDs, shell); err != nil {
		return nil, err
	}
	if !models.SupportedShell(shell) {
		return nil, fmt.Errorf("unsupported shell %q", shell)
	}
	return s.proposeByCompany(ctx, agentIDs, models.Job{Type: models.JobRunScript, Description: description, Shell: shell, Script: script, TimeoutSec: timeout, ExecutionMode: mode}, createdBy)
}

// ProposeBulkScript is ProposeBulk for a saved library script. Each job runs
// the script by id, as a run from a device's page does: with the parameter
// values given, and with the script's variables, whose values are looked up
// for each device (its own, its department's, site's or client's, or the
// global one) when the batch is approved and sent.
//
// Every device is checked before anything is created, and the whole deployment
// is refused if any of them could not run the script, naming them: a device too
// old for the shell, the parameters or the variables, or a variable with no
// value for that device. The same reasoning as ProposeBulk: a partial
// deployment would not be the one the approver is shown.
func (s *Service) ProposeBulkScript(ctx context.Context, agentIDs []string, sc *models.Script, params map[string]string, description, createdBy string, timeoutSec ...int) ([]BatchInfo, error) {
	timeout, err := resolveJobTimeout(timeoutSec)
	if err != nil {
		return nil, err
	}
	if sc == nil {
		return nil, fmt.Errorf("script required")
	}
	if sc.Pending {
		return nil, ErrScriptPending
	}
	if !models.SupportedShell(sc.Shell) {
		return nil, fmt.Errorf("unsupported shell %q", sc.Shell)
	}
	if err := s.checkFleetCanRunShell(ctx, agentIDs, sc.Shell); err != nil {
		return nil, err
	}
	var problems []string
	for _, id := range agentIDs {
		if err := s.checkLibraryRun(ctx, id, sc, params); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		shown, suffix := problems, ""
		if len(shown) > 10 {
			shown, suffix = shown[:10], fmt.Sprintf("; and %d more", len(problems)-10)
		}
		return nil, fmt.Errorf("%w: %s%s", ErrFleetCannotRun, strings.Join(shown, "; "), suffix)
	}
	scriptID := sc.ID
	tmpl := models.Job{
		Type: models.JobRunScript, Description: description, Shell: sc.Shell, Script: sc.Body, TimeoutSec: timeout,
		ScriptID: &scriptID, Params: params, Variables: sc.Variables, ExecutionMode: sc.ExecutionMode,
	}
	attachScriptSignature(&tmpl, sc)
	return s.proposeByCompany(ctx, agentIDs, tmpl, createdBy)
}

// ErrFleetCannotRun refuses a deployment some of its devices could not run.
var ErrFleetCannotRun = errors.New("some devices cannot run this script")

// checkLibraryRun is what running a saved script needs from one device: the
// checks RunScriptWithParams makes, with the device named in every message.
func (s *Service) checkLibraryRun(ctx context.Context, agentID string, sc *models.Script, params map[string]string) error {
	a, err := s.usableAgent(ctx, agentID)
	if err != nil {
		return fmt.Errorf("%s: %w", agentID, err)
	}
	if err := agentCanRunShell(a, sc.Shell); err != nil {
		return err
	}
	if len(params) > 0 {
		if err := agentAcceptsAutonomy(a); err != nil {
			return err
		}
	}
	if err := s.checkScriptVars(a, sc); err != nil {
		return err
	}
	if len(sc.Variables) > 0 {
		if _, _, err := s.resolveScriptVars(ctx, a.ID, sc.Variables); err != nil {
			return fmt.Errorf("%s: %w", a.Hostname, err)
		}
	}
	return nil
}

// proposeByCompany splits the target agents by company and creates one batch
// of tmpl per company. Agents with no company form their own batch.
func (s *Service) proposeByCompany(ctx context.Context, agentIDs []string, tmpl models.Job, createdBy string) ([]BatchInfo, error) {
	clientOf, err := s.store.ClientForAgents(ctx, agentIDs)
	if err != nil {
		return nil, err
	}
	byCompany := map[string][]string{}
	var order []string
	for _, id := range agentIDs {
		c := clientOf[id] // "" = no company (unassigned)
		if _, seen := byCompany[c]; !seen {
			order = append(order, c)
		}
		byCompany[c] = append(byCompany[c], id)
	}
	out := make([]BatchInfo, 0, len(order))
	for _, c := range order {
		jobsCreated, batchID, err := s.proposeBatchJobs(ctx, byCompany[c], tmpl, createdBy)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(jobsCreated))
		for i := range jobsCreated {
			ids[i] = jobsCreated[i].ID
		}
		out = append(out, BatchInfo{ClientID: c, BatchID: batchID, JobIDs: ids})
	}
	return out, nil
}

// ApproveBatch approves every still-awaiting job in a batch and dispatches each.
// Targets already rejected/removed are skipped. Returns how many were approved.
func (s *Service) ApproveBatch(ctx context.Context, batchID, approver string) (int, error) {
	jobs, err := s.store.ListJobsByBatch(ctx, batchID)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range jobs {
		if jobs[i].Status != models.JobAwaitingApproval {
			continue
		}
		if _, err := s.Approve(ctx, jobs[i].ID, approver); err == nil {
			n++
		}
	}
	s.audit(ctx, approver, "job.batch.approve", batchID, map[string]any{"approved": n})
	return n, nil
}

// RejectBatch rejects every still-awaiting job in a batch (cancels the deployment
// before anything runs). Returns how many were rejected.
func (s *Service) RejectBatch(ctx context.Context, batchID, actor string) (int, error) {
	jobs, err := s.store.ListJobsByBatch(ctx, batchID)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range jobs {
		if jobs[i].Status != models.JobAwaitingApproval {
			continue
		}
		if _, err := s.Reject(ctx, jobs[i].ID, actor); err == nil {
			n++
		}
	}
	s.audit(ctx, actor, "job.batch.reject", batchID, map[string]any{"rejected": n})
	return n, nil
}

// Cancel stops a job. Proposals (not yet dispatched) are rejected; in-flight
// jobs get a job_cancel pushed to the agent, which kills the process and reports
// the result. If the agent is offline the job is finalized as failed here.
func (s *Service) Cancel(ctx context.Context, jobID, actor string) (*models.Job, error) {
	j, err := s.store.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	switch j.Status {
	case models.JobCompleted, models.JobFailed, models.JobRejected:
		return nil, fmt.Errorf("job is %s, cannot cancel", j.Status)
	case models.JobAwaitingApproval:
		return s.Reject(ctx, jobID, actor)
	}
	frame, _ := encode(protocol.MsgJobCancel, protocol.JobCancelMsg{JobID: jobID})
	delivered := s.hub.Send(j.AgentID, frame)
	s.audit(ctx, actor, "job.cancel", jobID, map[string]any{"agent": j.AgentID, "host": s.hostname(ctx, j.AgentID), "delivered": delivered})
	if !delivered {
		_ = s.store.SetJobResult(ctx, jobID, models.JobFailed, -1, "", "canceled (agent offline)")
	}
	return s.store.GetJob(ctx, jobID)
}

// CompleteManual force-finalizes an in-flight job as completed (or failed) when
// the agent's result never arrived — e.g. the job_result frame was lost on a
// disconnect, stranding the job in 'sent'. Only in-flight jobs qualify; terminal
// and not-yet-approved jobs are rejected. Recorded in the audit trail as a manual
// action so the override is never silent.
func (s *Service) CompleteManual(ctx context.Context, jobID, actor string, success bool) (*models.Job, error) {
	j, err := s.store.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	switch j.Status {
	case models.JobPending, models.JobSent, models.JobRunning:
		// in-flight — allowed
	default:
		return nil, fmt.Errorf("job is %s, cannot complete manually", j.Status)
	}
	status := models.JobCompleted
	note := "marked complete manually by " + actor
	if !success {
		status = models.JobFailed
		note = "marked failed manually by " + actor
	}
	if err := s.store.SetJobResult(ctx, jobID, status, 0, note, ""); err != nil {
		return nil, err
	}
	s.audit(ctx, actor, "job.complete_manual", jobID, map[string]any{"agent": j.AgentID, "host": s.hostname(ctx, j.AgentID), "success": success})
	return s.store.GetJob(ctx, jobID)
}

// dispatch attempts to push a pending job to a connected agent.
func (s *Service) dispatch(ctx context.Context, j *models.Job) {
	if j.Autonomy != models.AutonomyNone {
		return
	} // autonomous jobs run now or never
	if j.Type == models.JobRunScript && models.StoredExecutionMode(j.ExecutionMode) == models.ExecSandboxed {
		a, err := s.store.GetAgent(ctx, j.AgentID)
		if err != nil {
			return // no such device to send to; the job stays where it is
		}
		if heldForAgentUpdate(a, j.ExecutionMode) {
			// A sandboxed script is never sent to an agent that would ignore the
			// mode and run it with full rights. The job is not failed either: it
			// stays pending, the console and the API tell the operator to update
			// the agent, and DispatchPending sends it once the device reports a
			// version that enforces the mode.
			return
		}
	}
	msg := protocol.JobMsg{
		JobID:           j.ID,
		Type:            j.Type,
		Shell:           j.Shell,
		Script:          j.Script,
		TimeoutSec:      j.TimeoutSec,
		Params:          j.Params,
		ExecutionMode:   j.ExecutionMode,
		ScriptSignature: j.ScriptSignature,
		ScriptParamDefs: j.ScriptParamDefs,
		ScriptVarNames:  j.ScriptVarNames,
	}
	if j.ScriptID != nil {
		msg.ScriptID = *j.ScriptID
	}
	revision, err := s.attachVars(ctx, &msg, j)
	if err != nil {
		if j.Status == models.JobSent {
			// Already delivered to the agent; it may still be executing across a
			// brief reconnect. Do not fail it and discard its eventual result.
			return
		}
		_ = s.store.SetJobResult(ctx, j.ID, models.JobFailed, 2, "", err.Error())
		return
	}
	frame, _ := encode(protocol.MsgJob, msg)
	send := func() bool { return s.hub.Send(j.AgentID, frame) }
	var sent bool
	if revision.IsZero() {
		sent = send()
	} else {
		sent, err = s.store.(scriptVariableStore).WithScriptVariablesDispatch(ctx, j.AgentID, revision, send)
	}
	if err != nil {
		if j.Status == models.JobSent {
			return // as above: the delivered run stands
		}
		_ = s.store.SetJobResult(ctx, j.ID, models.JobFailed, 2, "", "device scope changed before script variable dispatch")
		return
	}
	if sent {
		_ = s.store.SetJobStatus(ctx, j.ID, models.JobSent, nil)
	}
	// If offline, the job stays 'pending' and is delivered by DispatchPending
	// when the agent reconnects.
}

// checkScriptVars refuses a run that would need variables the agent cannot
// receive. CMD does not safely carry arbitrary variable values.
func (s *Service) checkScriptVars(a *models.Agent, sc *models.Script) error {
	if err := scriptvars.CheckShell(sc.Shell, len(sc.Variables)); err != nil {
		return err
	}
	if len(sc.Variables) == 0 {
		return nil
	}
	if !models.AgentVersionAtLeast(a.Version, models.MinAgentVersionScriptVars) {
		reported := a.Version
		if strings.TrimSpace(reported) == "" {
			reported = "unknown"
		}
		return fmt.Errorf("%s runs script variables only from agent %s or later; it reports %s",
			a.Hostname, models.MinAgentVersionScriptVars, reported)
	}
	return nil
}

// resolveScriptVars loads values for the snapshotted names. The returned
// secrets are plaintext and must not be stored on the job or written to the audit.
func (s *Service) resolveScriptVars(ctx context.Context, agentID string, names []string) (map[string]string, []string, error) {
	vs, ok := s.store.(scriptVariableStore)
	if s.cfg == nil || !ok {
		if len(names) > 0 {
			return nil, nil, fmt.Errorf("script variables are not available")
		}
		return nil, nil, nil
	}
	return vs.ResolveScriptVariables(ctx, s.cfg, agentID, names)
}

// attachVars adds built-ins and the job's snapshotted variables to the
// message sent to the agent, and stores only the ciphertext needed to redact
// the result. It does not put secret values on the job row.
func (s *Service) attachVars(ctx context.Context, msg *protocol.JobMsg, j *models.Job) (time.Time, error) {
	zero := time.Time{}
	if j.Type != models.JobRunScript {
		return zero, nil
	}
	if err := scriptvars.CheckShell(j.Shell, len(j.Variables)); err != nil {
		return zero, err
	}
	var checkRun *models.TaskCheckRun
	if j.RequiresCheckVars || j.TaskID != nil {
		if runs, ok := s.store.(checkRunStore); ok {
			run, err := runs.CheckRunForJob(ctx, j.ID)
			switch {
			case err == nil:
				checkRun = run
			case errors.Is(err, store.ErrNotFound):
				if j.RequiresCheckVars {
					return zero, fmt.Errorf("the check run that started this job no longer exists")
				}
			default:
				return zero, err
			}
		} else if j.RequiresCheckVars {
			return zero, fmt.Errorf("check runs are not available")
		}
	}
	if j.Shell == models.ShellCmd {
		return zero, nil
	}
	a, err := s.store.GetAgent(ctx, j.AgentID)
	if err != nil {
		return zero, err
	}
	if err := s.checkScriptVars(a, &models.Script{Shell: j.Shell, Variables: j.Variables}); err != nil {
		return zero, err
	}
	if !models.AgentVersionAtLeast(a.Version, models.MinAgentVersionScriptVars) {
		return zero, nil
	}
	vs, ok := s.store.(scriptVariableStore)
	if s.cfg == nil || !ok {
		if len(j.Variables) > 0 {
			return zero, fmt.Errorf("script variables are not available")
		}
		return zero, nil
	}
	revision, err := vs.ScriptVariableScopeRevision(ctx, j.AgentID)
	if err != nil {
		return zero, err
	}
	env, secrets, err := vs.ResolveScriptVariables(ctx, s.cfg, j.AgentID, j.Variables)
	if err != nil {
		return zero, err
	}
	if checkRun != nil && models.AgentVersionAtLeast(a.Version, models.MinAgentVersionCheckVars) {
		if env == nil {
			env = map[string]string{}
		}
		for name, value := range scriptvars.CheckBuiltins(scriptvars.CheckRun{
			CheckID: checkRun.CheckID, CheckName: checkRun.CheckName, CheckType: checkRun.CheckType,
			CheckStatus: checkRun.CheckStatus, CheckOutput: checkRun.CheckOutput, AlertID: checkRun.AlertID,
		}) {
			env[name] = value
		}
		if err := scriptvars.ValidEnvironmentSize(env); err != nil {
			return zero, err
		}
	}
	if len(env) == 0 {
		return zero, nil
	}
	if len(secrets) > 0 {
		for name, value := range env {
			for _, secret := range secrets {
				if value == secret {
					msg.SecretVars = append(msg.SecretVars, name)
					break
				}
			}
		}
		if err := vs.SaveJobRedactions(ctx, s.cfg, j.ID, secrets); err != nil {
			return zero, err
		}
	}
	msg.Vars = env
	return revision, nil
}

// redactJobOutput removes secret values from an agent's report before it is stored.
func (s *Service) redactJobOutput(ctx context.Context, jobID, stdout, stderr string) (string, string) {
	vs, ok := s.store.(scriptVariableStore)
	if !ok || s.cfg == nil {
		return stdout, stderr
	}
	blob, err := vs.JobRedactions(ctx, jobID)
	if err != nil {
		return "", "output withheld: secret redaction failed"
	}
	if blob == "" {
		return stdout, stderr
	}
	secrets, err := scriptvars.Open(s.cfg, blob)
	if err != nil {
		return "", "output withheld: secret redaction failed"
	}
	return scriptvars.Redact(stdout, secrets), scriptvars.Redact(stderr, secrets)
}

// DispatchPending re-sends all approved-but-undelivered jobs to a freshly
// connected agent.
func (s *Service) DispatchPending(ctx context.Context, agentID string) {
	jobs, err := s.store.ListDispatchableJobs(ctx, agentID)
	if err != nil {
		return
	}
	for i := range jobs {
		s.dispatch(ctx, &jobs[i])
	}
}

// OnResult records the outcome reported by an agent. It is idempotent: the agent
// now retries unacked results (at-least-once delivery), so a result for a job
// that is already terminal — finished earlier, or closed via manual complete —
// is accepted without re-writing state or the audit trail. A nil return means
// "durably handled", which is the caller's signal to ack so the agent drops it.
func (s *Service) OnResult(ctx context.Context, agentID string, res protocol.JobResultMsg) error {
	j, err := s.store.GetJob(ctx, res.JobID)
	if err != nil {
		return err
	}
	if j.AgentID != agentID {
		return fmt.Errorf("job result agent does not match job target")
	}
	switch j.Status {
	case models.JobCompleted, models.JobFailed, models.JobRejected:
		return nil // already finalized — idempotent no-op, still ack
	}
	status := models.JobCompleted
	if !res.Success {
		status = models.JobFailed
	}
	stdout, stderr := s.redactJobOutput(ctx, res.JobID, res.Stdout, res.Stderr)
	if err := s.store.SetJobResult(ctx, res.JobID, status, res.ExitCode, stdout, stderr); err != nil {
		return err
	}
	host := s.hostname(ctx, j.AgentID)
	// The shell travels with the result so the audit log can answer "which devices
	// could not run this interpreter" on its own. Exit 127 from a python job means
	// the device has none installed, and needing a join back to the job row to
	// learn that weakens the point of giving it a distinct code.
	detail := map[string]any{"host": host, "exit_code": res.ExitCode, "success": res.Success, "shell": j.Shell}
	if res.NotStarted {
		detail["not_started"] = true
	}
	s.audit(ctx, "agent", "job.result", res.JobID, detail)
	// The idempotency guard above means a retried result cannot mail twice: a job
	// that is already terminal returned before reaching this point.
	if status == models.JobFailed && s.notifier != nil {
		s.notifier.QueueJobFailed(ctx, j.AgentID, host, j.ID, j.Description)
	}
	// A job the agent never started (past its start deadline, usually a clock
	// ahead of the server's) is no evidence about the script: counted, one such
	// computer would withdraw a release for everyone after three tries.
	if j.Autonomy == models.AutonomyPreapproved && j.ScriptID != nil && !res.NotStarted {
		s.recordReleaseOutcome(ctx, j, host, status == models.JobCompleted)
	}
	return nil
}

// recordReleaseOutcome is the circuit breaker on released scripts: enough
// failed autonomous runs in a row withdraw the release, and the people who can
// see the device are told.
func (s *Service) recordReleaseOutcome(ctx context.Context, j *models.Job, host string, success bool) {
	as, ok := s.store.(AutonomyStore)
	if !ok {
		return
	}
	revoked, err := as.RecordAIScriptOutcome(ctx, *j.ScriptID, success, ReleaseFailureLimit)
	if err != nil || !revoked {
		return
	}
	name := *j.ScriptID
	if sc, err := as.GetScript(ctx, *j.ScriptID); err == nil {
		name = sc.Name
	}
	s.audit(ctx, "system", "script.ai_release.revoked", *j.ScriptID, map[string]any{
		"reason": "failed autonomous runs in a row", "failures": ReleaseFailureLimit, "last_job": j.ID, "host": host,
	})
	if rn, ok := s.notifier.(ReleaseNotifier); ok {
		rn.QueueAIReleaseRevoked(ctx, j.AgentID, host, *j.ScriptID, name, ReleaseFailureLimit)
	}
}

// hostname resolves an agent's hostname for audit labels (best-effort). The
// audit target stays the UUID; this only adds a human-readable label into detail
// so the audit report can name the device even after it is deleted or renamed.
func (s *Service) hostname(ctx context.Context, agentID string) string {
	if agentID == "" {
		return ""
	}
	if a, err := s.store.GetAgent(ctx, agentID); err == nil && a != nil {
		return a.Hostname
	}
	return ""
}

func (s *Service) audit(ctx context.Context, actor, action, target string, detail map[string]any) {
	var raw []byte
	if detail != nil {
		raw, _ = json.Marshal(detail)
	}
	_ = s.store.AddAudit(ctx, actor, action, target, raw)
}

// encode wraps a payload in a protocol envelope.
func encode(typ string, payload any) ([]byte, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return json.Marshal(protocol.Envelope{Type: typ, Data: data})
}
