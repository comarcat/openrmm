package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/store"
)

func applyCheckDefaults(body []byte, c *models.Check, existing *models.Check) {
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(body, &raw)
	setInt := func(key string, target *int, createDefault int, old int) {
		if _, ok := raw[key]; ok {
			return
		}
		if existing != nil {
			*target = old
		} else {
			*target = createDefault
		}
	}
	setFloat := func(key string, target *float64, createDefault float64, old float64) {
		if _, ok := raw[key]; ok {
			return
		}
		if existing != nil {
			*target = old
		} else {
			*target = createDefault
		}
	}
	setInt("interval_sec", &c.IntervalSec, 300, valueOrZero(existing, func(x *models.Check) int { return x.IntervalSec }))
	setInt("failure_count", &c.FailureCount, 2, valueOrZero(existing, func(x *models.Check) int { return x.FailureCount }))
	setInt("recovery_count", &c.RecoveryCount, 2, valueOrZero(existing, func(x *models.Check) int { return x.RecoveryCount }))
	setInt("cooldown_sec", &c.CooldownSec, 300, valueOrZero(existing, func(x *models.Check) int { return x.CooldownSec }))
	setInt("timeout_sec", &c.TimeoutSec, 180, valueOrZero(existing, func(x *models.Check) int { return x.TimeoutSec }))
	oldPolicy := models.TimeoutPolicyCount
	if existing != nil && existing.TimeoutPolicy != "" {
		oldPolicy = existing.TimeoutPolicy
	}
	if _, ok := raw["timeout_policy"]; !ok {
		c.TimeoutPolicy = oldPolicy
	}
	oldHysteresis := 0.0
	if existing != nil {
		oldHysteresis = existing.Hysteresis
	}
	setFloat("hysteresis", &c.Hysteresis, 2, oldHysteresis)
	if existing != nil {
		if _, ok := raw["enabled"]; !ok {
			c.Enabled = existing.Enabled
		}
		if _, ok := raw["config"]; !ok {
			c.Config = existing.Config
		}
		if _, ok := raw["warn_threshold"]; !ok {
			c.WarnThreshold = existing.WarnThreshold
		}
		if _, ok := raw["err_threshold"]; !ok {
			c.ErrThreshold = existing.ErrThreshold
		}
	}
}

func valueOrZero[T any](v *models.Check, f func(*models.Check) T) (zero T) {
	if v != nil {
		return f(v)
	}
	return zero
}

// validateSchedule normalizes and validates a task's schedule fields for its
// kind. It mutates t (clamping the weekday bitmask) and returns a user-facing
// error for anything the scheduler could not act on.

// enabledDefaultTrue reports the desired enabled flag: true unless the JSON body
// explicitly set "enabled": false.
func enabledDefaultTrue(body []byte) bool {
	var probe struct {
		Enabled *bool `json:"enabled"`
	}
	_ = json.Unmarshal(body, &probe)
	return probe.Enabled == nil || *probe.Enabled
}

// decodeTaskPayload decodes a task body. timeout_sec is read by the outer
// field, which shadows the task's own, so an omitted one takes fallbackTimeout
// (the default on create, the task's current limit on update) and an explicit
// one is validated however its key is spelled.
func decodeTaskPayload(body []byte, fallbackTimeout int) (models.Task, error) {
	var req struct {
		models.Task
		TimeoutSec models.OptionalTimeoutSec `json:"timeout_sec"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		if timeoutErr := (*models.TimeoutSecError)(nil); errors.As(err, &timeoutErr) {
			return models.Task{}, timeoutErr
		}
		return models.Task{}, errors.New("invalid body")
	}
	t := req.Task
	t.TimeoutSec = req.TimeoutSec.Resolve(fallbackTimeout)
	return t, nil
}

// ---------- checks ----------

// requireCheck loads a check the caller may see (manage false) or change
// (manage true), with its attachments as the caller may see them; the
// decision itself reads every attachment (requireAttachments).
func (s *Server) requireCheck(w http.ResponseWriter, r *http.Request, id string, manage bool) (*models.Check, bool) {
	c, err := s.store.GetCheck(r.Context(), id)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return nil, false
	}
	if !s.requireAttachments(w, r, c.Attachments, manage) {
		return nil, false
	}
	if err := s.redactCheck(r, c); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	return c, true
}

// requireTask is requireCheck for a scheduled task.
func (s *Server) requireTask(w http.ResponseWriter, r *http.Request, id string, manage bool) (*models.Task, bool) {
	t, err := s.store.GetTask(r.Context(), id)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return nil, false
	}
	if !s.requireTaskAccess(w, r, t, manage) {
		return nil, false
	}
	if err := s.redactTask(r, t); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	return t, true
}

func (s *Server) listChecks(w http.ResponseWriter, r *http.Request) {
	agentID := r.URL.Query().Get("agent_id")
	policyID := r.URL.Query().Get("policy_id")
	if agentID != "" && !s.requireAgent(w, r, agentID) {
		return
	}
	if policyID != "" && !s.requirePolicy(w, r, policyID, false) {
		return
	}
	p, errMsg := parseListQuery(r, 0)
	if errMsg != "" {
		writeErr(w, http.StatusBadRequest, errMsg)
		return
	}
	checks, err := s.store.ListChecks(r.Context(), agentID, policyID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.scopeUserID(r) != "" {
		f := checks[:0]
		for _, c := range checks {
			visible, _, err := s.attachmentAccess(r, c.Attachments)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if !visible {
				continue
			}
			if err := s.redactCheck(r, &c); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			f = append(f, c)
		}
		checks = f
	}
	if p.Q != "" {
		matched := checks[:0]
		for _, c := range checks {
			fields := make([]string, 0, 3+len(c.Attachments))
			fields = append(fields, c.Name, c.Type, c.ProposedBy)
			for _, att := range c.Attachments {
				fields = append(fields, att.Name)
			}
			if anyContainsFold(p.Q, fields...) {
				matched = append(matched, c)
			}
		}
		checks = matched
	}
	checks, total := slicePage(checks, p.Limit, p.Offset)
	uid := s.scopeUserID(r)
	for i := range checks {
		instances, err := s.store.CheckInstances(r.Context(), checks[i].ID, uid, uid != "")
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		checks[i].Instances = instances
		checks[i].Summary = summarizeCheckInstances(instances)
	}
	resp := map[string]any{"checks": checks, "total": total}
	if p.HasPagination {
		resp["limit"] = p.Limit
		resp["offset"] = p.Offset
	}
	writeJSON(w, http.StatusOK, resp)
}

func summarizeCheckInstances(instances []models.CheckInstance) *models.CheckSummary {
	var out models.CheckSummary
	out.Total = len(instances)
	for i := range instances {
		switch instances[i].Status {
		case models.CheckPassing:
			out.Passing++
		case models.CheckWarning:
			out.Warning++
		case models.CheckFailing:
			out.Failing++
		default:
			out.Unknown++
		}
	}
	return &out
}

func (s *Server) createCheck(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var c models.Check
	if err := json.Unmarshal(body, &c); err != nil || c.Type == "" {
		writeErr(w, http.StatusBadRequest, "type required")
		return
	}
	atts, ok := s.requestedAttachments(w, r, c.Attachments, c.SingleAgentID, c.SinglePolicyID)
	if !ok {
		return
	}
	c.Attachments = atts
	// Provenance is the server's to record: a person's check has none, and a
	// client cannot pass one off as an approved AI proposal.
	c.ProposedBy, c.ApprovedBy = "", ""
	c.Enabled = enabledDefaultTrue(body)
	applyCheckDefaults(body, &c, nil)
	if err := models.ValidateCheck(&c); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if c.OverridesParent() && !s.requireUnrestricted(w, r, "parent rule replacements") {
		return
	}
	out, err := s.store.CreateCheck(r.Context(), &c)
	if err != nil {
		writeConfigError(w, err)
		return
	}
	s.auditServerRule(r, out, "create")
	if !models.IsServerRule(out.Type) {
		s.auditConfig(r, "check.create", out.ID, checkAuditDetail(out))
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	existing, ok := s.requireCheck(w, r, id, true)
	if !ok {
		return
	}
	body, _ := io.ReadAll(r.Body)
	var c models.Check
	if err := json.Unmarshal(body, &c); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	// Where a check applies changes through its attachments endpoints; an edit
	// that names other targets is refused rather than silently ignored.
	if !unchangedTargets(c.Attachments, c.SingleAgentID, c.SinglePolicyID, existing.Attachments) {
		writeErr(w, http.StatusBadRequest, "change where a check applies through /api/checks/{id}/attachments")
		return
	}
	c.ID = id
	c.Attachments = existing.Attachments
	applyCheckDefaults(body, &c, existing)
	if err := models.ValidateCheck(&c); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if c.OverridesParent() && !s.requireUnrestricted(w, r, "parent rule replacements") {
		return
	}
	c.ApprovedBy = acceptProposal(r, existing.ProposedBy, existing.ApprovedBy, c.Enabled)
	if err := s.store.UpdateCheck(r.Context(), &c); err != nil {
		writeConfigError(w, err)
		return
	}
	if existing.ProposedBy != "" && existing.ApprovedBy == "" && c.ApprovedBy != "" {
		_ = s.store.AddAudit(r.Context(), actorOf(r), "check.approve", id, auditLabel("name", c.Name))
	}
	if (existing.Enabled && !c.Enabled) || existing.Type != c.Type {
		if err := s.cleanupCheckTargets(r, existing, "disabled", "Check disabled by an operator."); err != nil {
			writeErr(w, http.StatusInternalServerError, "check targets could not be cleaned up")
			return
		}
	}
	out, err := s.store.GetCheck(r.Context(), c.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if models.IsServerRule(existing.Type) && !models.IsServerRule(out.Type) {
		s.auditServerRule(r, existing, "update")
	} else {
		s.auditServerRule(r, out, "update")
	}
	if !models.IsServerRule(existing.Type) || !models.IsServerRule(out.Type) {
		changed := changedFieldNames(checkAuditFields(existing, out))
		if existing.ProposedBy != "" && existing.ApprovedBy == "" && out.ApprovedBy != "" {
			changed = withoutField(changed, "enabled")
		}
		if len(changed) > 0 {
			s.auditConfig(r, "check.update", out.ID, map[string]any{"name": out.Name, "type": out.Type, "changed": changed, "enabled": out.Enabled})
		}
	}
	if err := s.redactCheck(r, out); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteCheck(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	check, ok := s.requireCheck(w, r, id, true)
	if !ok {
		return
	}
	if err := s.cleanupCheckTargets(r, check, "removed", "Check removed by an operator."); err != nil {
		writeErr(w, http.StatusInternalServerError, "check targets could not be cleaned up")
		return
	}
	if err := s.store.DeleteCheck(r.Context(), id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.auditServerRule(r, check, "delete")
	if !models.IsServerRule(check.Type) {
		s.auditConfig(r, "check.delete", id, map[string]any{"name": check.Name, "type": check.Type})
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) cleanupCheckTargets(r *http.Request, check *models.Check, kind, note string) error {
	if models.IsServerRule(check.Type) {
		return nil // the next evaluation applies the replacement rule or fleet default
	}
	uid := s.scopeUserID(r)
	instances, err := s.store.CheckInstances(r.Context(), check.ID, uid, uid != "")
	if err != nil {
		return err
	}
	checkID := check.ID
	for _, instance := range instances {
		agentID := instance.AgentID
		if _, err := s.store.CancelPendingCheckExecutions(r.Context(), checkID, &agentID); err != nil {
			return err
		}
		if _, err := s.store.ResolveAlertSource(r.Context(), models.AlertSourceCheck,
			&checkID, &agentID, actorOf(r), kind, note, time.Now()); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) listCheckResults(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireCheck(w, r, chi.URLParam(r, "id"), false); !ok {
		return
	}
	agentID := r.URL.Query().Get("agent_id")
	if agentID != "" && !s.requireAgent(w, r, agentID) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	uid := s.scopeUserID(r)
	results, err := s.store.ListCheckResultsForUser(r.Context(), chi.URLParam(r, "id"),
		agentID, uid, uid != "", limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) listCheckInstances(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, ok := s.requireCheck(w, r, id, false); !ok {
		return
	}
	uid := s.scopeUserID(r)
	instances, err := s.store.CheckInstances(r.Context(), id, uid, uid != "")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"instances": instances,
		"summary":   summarizeCheckInstances(instances),
	})
}

// ---------- tasks ----------

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	agentID := r.URL.Query().Get("agent_id")
	policyID := r.URL.Query().Get("policy_id")
	if agentID != "" && !s.requireAgent(w, r, agentID) {
		return
	}
	if policyID != "" && !s.requirePolicy(w, r, policyID, false) {
		return
	}
	p, errMsg := parseListQuery(r, 0)
	if errMsg != "" {
		writeErr(w, http.StatusBadRequest, errMsg)
		return
	}
	tasks, err := s.store.ListTasks(r.Context(), agentID, policyID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.scopeUserID(r) != "" {
		f := tasks[:0]
		for _, t := range tasks {
			visible, _, err := s.taskAccess(r, &t)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if !visible {
				continue
			}
			if err := s.redactTask(r, &t); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			f = append(f, t)
		}
		tasks = f
	}
	if p.Q != "" {
		matched := tasks[:0]
		for _, t := range tasks {
			fields := make([]string, 0, 5+len(t.Attachments))
			fields = append(fields, t.Name, t.ScheduleKind, t.Shell, t.Timezone, t.ProposedBy)
			for _, att := range t.Attachments {
				fields = append(fields, att.Name)
			}
			if anyContainsFold(p.Q, fields...) {
				matched = append(matched, t)
			}
		}
		tasks = matched
	}
	tasks, total := slicePage(tasks, p.Limit, p.Offset)
	resp := map[string]any{"tasks": tasks, "total": total}
	if p.HasPagination {
		resp["limit"] = p.Limit
		resp["offset"] = p.Offset
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	t, err := decodeTaskPayload(body, models.DefaultJobTimeoutSec)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if t.ScheduleKind == models.ScheduleCheckFailure {
		// It runs where its checks fail, so it takes no targets, and the
		// checks are what the caller must be allowed to change.
		if len(t.Attachments) > 0 || t.SingleAgentID != nil || t.SinglePolicyID != nil {
			writeErr(w, http.StatusBadRequest, "a task that runs on check failure has no targets of its own; it runs where its checks fail")
			return
		}
	} else {
		atts, ok := s.requestedAttachments(w, r, t.Attachments, t.SingleAgentID, t.SinglePolicyID)
		if !ok {
			return
		}
		t.Attachments = atts
	}
	if t.ScheduleKind == "" {
		t.ScheduleKind = models.ScheduleInterval
	}
	if t.Shell == "" {
		t.Shell = models.ShellBash
	}
	if err := models.ValidateSchedule(&t); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	t.Enabled = enabledDefaultTrue(body)
	// Provenance is the server's to record: a person's task has none.
	t.ProposedBy, t.ApprovedBy = "", ""
	if t.ScheduleKind == models.ScheduleCheckFailure {
		if !hasPermission(r, models.PermChecksView) {
			writeErr(w, http.StatusForbidden, "missing permission: "+models.PermChecksView)
			return
		}
		s.configWrite(w, r, func(tx *Server, rec *stepRecorder, r *http.Request) error {
			if err := tx.store.LockTriggerChecks(r.Context(), t.TriggerCheckIDs, tx.scopeUserID(r) != ""); err != nil {
				return err
			}
			if !tx.requireTriggerChecks(rec, r, t.TriggerCheckIDs) {
				return errConfigResponse
			}
			out, err := tx.store.CreateTask(r.Context(), &t)
			if err != nil {
				writeConfigError(rec, err)
				return errConfigResponse
			}
			tx.auditConfig(r, "task.create", out.ID, taskAuditDetail(out))
			writeJSON(rec, http.StatusCreated, out)
			return nil
		})
		return
	}
	out, err := s.store.CreateTask(r.Context(), &t)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	s.auditConfig(r, "task.create", out.ID, taskAuditDetail(out))
	writeJSON(w, http.StatusCreated, out)
}

// acceptProposal records who released an AI-authored definition. Enabling one is
// the review: the row was inert until a person looked at it, and the database
// refuses to enable an unreviewed proposal, so this is what turns a proposal into
// live configuration. Provenance is untouched — proposed_by outlives acceptance,
// so the row still says an AI wrote it long after someone approved it.
func acceptProposal(r *http.Request, proposedBy, approvedBy string, enabled bool) string {
	if proposedBy == "" {
		return approvedBy // authored by a person; nothing to accept
	}
	if enabled && approvedBy == "" {
		return actorOf(r)
	}
	return approvedBy
}

func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	existing, ok := s.requireTask(w, r, id, true)
	if !ok {
		return
	}
	// The audit compares the stored task before and after, unredacted: the
	// caller's view can leave out trigger checks it may not see.
	before, err := s.store.GetTask(r.Context(), id)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	// Older API clients that omit timeout_sec preserve the task's current limit.
	t, err := decodeTaskPayload(body, existing.TimeoutSec)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var opts struct {
		ClearTargets bool `json:"clear_targets"`
	}
	_ = json.Unmarshal(body, &opts)
	t.ID = id
	if t.ScheduleKind == "" {
		t.ScheduleKind = models.ScheduleInterval
	}
	clearTargets := opts.ClearTargets && t.ScheduleKind == models.ScheduleCheckFailure && existing.ScheduleKind != models.ScheduleCheckFailure
	if opts.ClearTargets && !clearTargets {
		writeErr(w, http.StatusBadRequest, "clear_targets may only be used when switching a task to run on check failure")
		return
	}
	if clearTargets {
		if len(t.Attachments) > 0 || t.SingleAgentID != nil || t.SinglePolicyID != nil {
			writeErr(w, http.StatusBadRequest, "a task that runs on check failure has no targets of its own; it runs where its checks fail")
			return
		}
	} else if !unchangedTargets(t.Attachments, t.SingleAgentID, t.SinglePolicyID, existing.Attachments) {
		writeErr(w, http.StatusBadRequest, "change where a task applies through /api/tasks/{id}/attachments")
		return
	}
	keepTriggerFields(body, &t, existing)
	if t.ScheduleKind == models.ScheduleCheckFailure {
		t.Attachments = nil
	}
	if err := models.ValidateSchedule(&t); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if t.ScheduleKind == models.ScheduleCheckFailure {
		if err := s.store.LockTriggerChecks(r.Context(), t.TriggerCheckIDs, s.scopeUserID(r) != ""); err != nil {
			writeConfigError(w, err)
			return
		}
		if !s.requireTriggerChecks(w, r, t.TriggerCheckIDs) {
			return
		}
	}
	t.ApprovedBy = acceptProposal(r, existing.ProposedBy, existing.ApprovedBy, t.Enabled)
	var saveErr error
	if clearTargets {
		saveErr = s.store.UpdateTaskClearingTargets(r.Context(), &t)
	} else {
		saveErr = s.store.UpdateTask(r.Context(), &t)
	}
	if saveErr != nil {
		if errors.Is(saveErr, store.ErrConfigBusy) {
			writeConfigError(w, saveErr)
			return
		}
		status := httpStatusFor(saveErr)
		if status == http.StatusBadRequest {
			status = http.StatusInternalServerError
		}
		writeErr(w, status, saveErr.Error())
		return
	}
	approved := existing.ProposedBy != "" && existing.ApprovedBy == "" && t.ApprovedBy != ""
	if approved {
		_ = s.store.AddAudit(r.Context(), actorOf(r), "task.approve", id, alertAuditDetail(map[string]any{"name": t.Name, "timeout_sec": t.TimeoutSec}))
	}
	var changed []string
	if after, err := s.store.GetTask(r.Context(), id); err == nil {
		changed = changedFieldNames(taskAuditFields(before, after))
	}
	if approved {
		changed = withoutField(changed, "enabled")
	}
	if clearTargets {
		changed = append(changed, "targets")
	}
	if len(changed) > 0 {
		s.auditConfig(r, "task.update", id, map[string]any{"name": t.Name, "changed": changed, "enabled": t.Enabled})
	}
	s.writeTask(w, r, t.ID, http.StatusOK)
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	task, ok := s.requireTask(w, r, id, true)
	if !ok {
		return
	}
	if err := s.store.DeleteTask(r.Context(), id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.auditConfig(r, "task.delete", id, map[string]any{"name": task.Name, "schedule_kind": task.ScheduleKind})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// taskTargetAgents resolves the agents a task runs on, through every one of its
// attachments and once each, narrowed to the caller's access scope.
func (s *Server) taskTargetAgents(r *http.Request, t *models.Task) ([]string, error) {
	lookup := s.store.AgentIDsForTask
	if t.ScheduleKind == models.ScheduleCheckFailure {
		lookup = s.store.AgentIDsForTaskTriggers // where its checks apply
	}
	ids, err := lookup(r.Context(), t.ID)
	if err != nil {
		return nil, err
	}
	if set, scoped, err := s.scopedAgentSet(r); err != nil {
		return nil, err
	} else if scoped {
		f := ids[:0]
		for _, id := range ids {
			id := id
			if inScope(set, &id) {
				f = append(f, id)
			}
		}
		ids = f
	}
	return ids, nil
}

// taskTargets reports how many agents a "run now" would hit, so the UI can
// confirm ("Run on N agents?") before firing.
func (s *Server) taskTargets(w http.ResponseWriter, r *http.Request) {
	t, ok := s.requireTask(w, r, chi.URLParam(r, "id"), false)
	if !ok {
		return
	}
	ids, err := s.taskTargetAgents(r, t)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": len(ids)})
}

// runTask executes a scheduled task on demand, enqueuing its script on every
// target agent right now (outside the schedule), the same way the scheduler
// would. Offline agents receive it on reconnect. Read-only tasks aside, this is
// gated by tasks.manage.
func (s *Server) runTask(w http.ResponseWriter, r *http.Request) {
	t, ok := s.requireTask(w, r, chi.URLParam(r, "id"), false)
	if !ok {
		return
	}
	if t.ProposedBy != "" && t.ApprovedBy == "" {
		writeErr(w, http.StatusConflict, "this task is a proposal awaiting review; approve it first")
		return
	}
	if t.ScheduleKind == models.ScheduleCheckFailure {
		writeErr(w, http.StatusConflict, "this task runs when one of its checks fails, on that device; it cannot be run on demand")
		return
	}
	ids, err := s.taskTargetAgents(r, t)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var library *models.Script
	shell, script := t.Shell, t.Script
	if t.ScriptID != nil {
		if sc, err := s.store.GetScript(r.Context(), *t.ScriptID); err == nil {
			library = sc
			shell, script = sc.Shell, sc.Body
		}
	}
	tid := t.ID
	queued := 0
	for _, id := range ids {
		if _, err := s.jobs.RunAutomatedWithTimeout(r.Context(), id, shell, script, "task: "+t.Name+" (manual run)", &tid, t.TimeoutSec, t.ExecutionMode, library); err != nil {
			log.Printf("run task %s on %s: %v", t.ID, id, err)
			continue
		}
		queued++
	}
	if queued > 0 {
		_ = s.store.AddAudit(r.Context(), actorOf(r), "task.start", t.ID, alertAuditDetail(map[string]any{"name": t.Name, "queued": queued, "timeout_sec": t.TimeoutSec, "execution_mode": effectiveTaskMode(t, library)}))
	}
	writeJSON(w, http.StatusOK, map[string]any{"queued": queued})
}

// effectiveTaskMode is the mode a task's jobs run in: the task's own, lowered to
// sandboxed when the library script it runs is. It is what jobs.runAutomated
// applies, stated here for the audit record.
func effectiveTaskMode(t *models.Task, library *models.Script) string {
	mode := models.StoredExecutionMode(t.ExecutionMode)
	if library != nil {
		mode = models.LeastPrivileged(mode, library.ExecutionMode)
	}
	return mode
}

// ---------- alerts ----------

func parseAlertCursor(raw string) (*time.Time, string, error) {
	if raw == "" {
		return nil, "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, "", fmt.Errorf("invalid cursor")
	}
	parts := strings.SplitN(string(b), "|", 2)
	if len(parts) != 2 {
		return nil, "", fmt.Errorf("invalid cursor")
	}
	at, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return nil, "", fmt.Errorf("invalid cursor")
	}
	if _, err := uuid.Parse(parts[1]); err != nil {
		return nil, "", fmt.Errorf("invalid cursor")
	}
	return &at, parts[1], nil
}

func alertCursor(a *models.Alert) string {
	return base64.RawURLEncoding.EncodeToString([]byte(a.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + a.ID))
}

func parseAlertTime(raw, field string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("%s must use RFC3339", field)
	}
	return &at, nil
}

func alertAuditDetail(value map[string]any) []byte {
	b, _ := json.Marshal(value)
	return b
}

func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status, severity, sourceType := q.Get("status"), q.Get("severity"), q.Get("source_type")
	if status != "" && !oneOf(status, "open", models.AlertNew, models.AlertAcked, models.AlertSuppressed, models.AlertResolved) {
		writeErr(w, http.StatusBadRequest, "invalid alert status")
		return
	}
	if severity != "" && !oneOf(severity, models.SeverityInfo, models.SeverityWarning, models.SeverityError) {
		writeErr(w, http.StatusBadRequest, "invalid alert severity")
		return
	}
	if sourceType != "" && !oneOf(sourceType, models.AlertSourceCheck, models.AlertSourceTask,
		models.AlertSourceAgent, models.AlertSourceSystem, models.AlertSourceRule, "job", "patch", "update", "backup", "security") {
		writeErr(w, http.StatusBadRequest, "invalid alert source_type")
		return
	}
	for name, value := range map[string]string{
		"agent_id": q.Get("agent_id"), "site_id": q.Get("site_id"),
		"client_id": q.Get("client_id"), "group_id": q.Get("group_id"),
	} {
		if value != "" {
			if _, err := uuid.Parse(value); err != nil {
				writeErr(w, http.StatusBadRequest, name+" must be a UUID")
				return
			}
		}
	}
	if len(strings.TrimSpace(q.Get("q"))) > 200 {
		writeErr(w, http.StatusBadRequest, "q must be at most 200 characters")
		return
	}
	limit, err := strconv.Atoi(q.Get("limit"))
	if q.Get("limit") == "" {
		limit = 50
	} else if err != nil || limit < 1 || limit > 200 {
		writeErr(w, http.StatusBadRequest, "limit must be between 1 and 200")
		return
	}
	beforeTime, beforeID, err := parseAlertCursor(q.Get("cursor"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	from, err := parseAlertTime(q.Get("from"), "from")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	to, err := parseAlertTime(q.Get("to"), "to")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if from != nil && to != nil && from.After(*to) {
		writeErr(w, http.StatusBadRequest, "from must not be after to")
		return
	}
	uid := s.scopeUserID(r)
	opts := store.AlertListOptions{
		Limit: limit, BeforeTime: beforeTime, BeforeID: beforeID,
		Status: status, Severity: severity, SourceType: sourceType,
		AgentID: q.Get("agent_id"), SiteID: q.Get("site_id"),
		ClientID: q.Get("client_id"), GroupID: q.Get("group_id"),
		Query: q.Get("q"), From: from, To: to, UserID: uid, Scoped: uid != "",
	}
	alerts, err := s.store.ListAlertsPage(r.Context(), opts)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	counts, err := s.store.AlertCounts(r.Context(), uid, uid != "")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	next := ""
	if len(alerts) > limit {
		alerts = alerts[:limit]
		next = alertCursor(&alerts[len(alerts)-1])
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": alerts, "counts": counts, "next_cursor": next})
}

func (s *Server) requireAlertAccess(w http.ResponseWriter, r *http.Request, alertID string) (*models.Alert, bool) {
	if _, err := uuid.Parse(alertID); err != nil {
		writeErr(w, http.StatusNotFound, "alert not found")
		return nil, false
	}
	if uid := s.scopeUserID(r); uid != "" {
		allowed, err := s.store.AlertAllowedForUser(r.Context(), uid, alertID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return nil, false
		}
		if !allowed {
			writeErr(w, http.StatusForbidden, "alert is outside your access scope")
			return nil, false
		}
	}
	alert, err := s.store.GetAlert(r.Context(), alertID)
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return nil, false
	}
	return alert, true
}

func (s *Server) getAlert(w http.ResponseWriter, r *http.Request) {
	alert, ok := s.requireAlertAccess(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	events, err := s.store.ListAlertEvents(r.Context(), alert.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"alert": alert, "events": events})
}

func (s *Server) listAlertEvents(w http.ResponseWriter, r *http.Request) {
	alert, ok := s.requireAlertAccess(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	events, err := s.store.ListAlertEvents(r.Context(), alert.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

type alertActionRequest struct {
	Note            string     `json:"note"`
	ExpectedVersion *int64     `json:"expected_version"`
	SilenceUntil    *time.Time `json:"silence_until"`
}

func decodeAlertAction(r *http.Request) (alertActionRequest, error) {
	var in alertActionRequest
	err := decode(r, &in)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > 1000 {
		return in, fmt.Errorf("note must be at most 1000 characters")
	}
	if in.ExpectedVersion != nil && *in.ExpectedVersion < 1 {
		return in, fmt.Errorf("expected_version must be positive")
	}
	return in, err
}

func (s *Server) transitionAlert(w http.ResponseWriter, r *http.Request, action string) {
	id := chi.URLParam(r, "id")
	if _, ok := s.requireAlertAccess(w, r, id); !ok {
		return
	}
	in, err := decodeAlertAction(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	if action == "suppress" {
		if in.SilenceUntil == nil || !in.SilenceUntil.After(time.Now()) || in.SilenceUntil.After(time.Now().AddDate(1, 0, 0)) {
			writeErr(w, http.StatusBadRequest, "silence_until must be in the future and at most one year away")
			return
		}
	}
	alert, err := s.store.TransitionAlert(r.Context(), id, store.AlertAction{
		Action: action, Actor: actorOf(r), Note: in.Note,
		ExpectedVersion: in.ExpectedVersion, SilenceUntil: in.SilenceUntil,
	})
	if err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	_ = s.store.AddAudit(r.Context(), actorOf(r), "alert."+action, id,
		alertTransitionAuditDetail(alert, in.Note))
	writeJSON(w, http.StatusOK, alert)
}

// Snapshot a readable target while preserving the alert UUID as the audit key.
// The hostname survives device deletion; message names system-only alerts.
func alertTransitionAuditDetail(alert *models.Alert, note string) []byte {
	detail := map[string]any{"note": note, "version": alert.Version}
	if alert.AgentHostname != "" {
		detail["hostname"] = alert.AgentHostname
	}
	if alert.Message != "" {
		detail["name"] = alert.Message
	}
	if alert.AgentSnapshotID != nil {
		detail["agent"] = *alert.AgentSnapshotID
	} else if alert.AgentID != nil {
		detail["agent"] = *alert.AgentID
	}
	return alertAuditDetail(detail)
}

func (s *Server) ackAlert(w http.ResponseWriter, r *http.Request) {
	s.transitionAlert(w, r, "ack")
}

func (s *Server) resolveAlert(w http.ResponseWriter, r *http.Request) {
	s.transitionAlert(w, r, "resolve")
}

func (s *Server) suppressAlert(w http.ResponseWriter, r *http.Request) {
	s.transitionAlert(w, r, "suppress")
}

func (s *Server) bulkAlertAction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs              []string         `json:"ids"`
		Action           string           `json:"action"`
		Note             string           `json:"note"`
		SilenceUntil     *time.Time       `json:"silence_until"`
		ExpectedVersions map[string]int64 `json:"expected_versions"`
	}
	if err := decode(r, &in); err != nil || len(in.IDs) == 0 || len(in.IDs) > 100 ||
		!oneOf(in.Action, "ack", "resolve", "suppress") {
		writeErr(w, http.StatusBadRequest, "ids (1-100) and a supported action are required")
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > 1000 {
		writeErr(w, http.StatusBadRequest, "note must be at most 1000 characters")
		return
	}
	for id, version := range in.ExpectedVersions {
		if version < 1 {
			writeErr(w, http.StatusBadRequest, "expected version for "+id+" must be positive")
			return
		}
	}
	if in.Action == "suppress" && (in.SilenceUntil == nil || !in.SilenceUntil.After(time.Now()) || in.SilenceUntil.After(time.Now().AddDate(1, 0, 0))) {
		writeErr(w, http.StatusBadRequest, "silence_until must be in the future and at most one year away")
		return
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(in.IDs))
	for _, id := range in.IDs {
		if seen[id] {
			continue
		}
		if _, ok := s.requireAlertAccess(w, r, id); !ok {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	updated := make([]models.Alert, 0, len(ids))
	failures := make([]map[string]string, 0)
	for _, id := range ids {
		var expected *int64
		if value, ok := in.ExpectedVersions[id]; ok {
			v := value
			expected = &v
		}
		alert, err := s.store.TransitionAlert(r.Context(), id, store.AlertAction{
			Action: in.Action, Actor: actorOf(r), Note: in.Note,
			ExpectedVersion: expected, SilenceUntil: in.SilenceUntil,
		})
		if err != nil {
			failures = append(failures, map[string]string{"id": id, "error": err.Error()})
			continue
		}
		updated = append(updated, *alert)
	}
	_ = s.store.AddAudit(r.Context(), actorOf(r), "alert.bulk."+in.Action, "alerts",
		alertAuditDetail(map[string]any{"requested": len(ids), "updated": len(updated), "failed": len(failures)}))
	code := http.StatusOK
	if len(failures) > 0 {
		code = http.StatusMultiStatus
	}
	writeJSON(w, code, map[string]any{"alerts": updated, "errors": failures})
}

func validSuppressionScope(scopeType string) bool {
	return oneOf(scopeType, models.ScopeAgent, models.ScopeSite, models.ScopeClient,
		models.ScopeGroup, "check", "policy")
}

func (s *Server) requireSuppressionScope(w http.ResponseWriter, r *http.Request, scopeType, scopeID string) bool {
	if _, err := uuid.Parse(scopeID); err != nil || !validSuppressionScope(scopeType) {
		writeErr(w, http.StatusBadRequest, "invalid suppression scope")
		return false
	}
	switch scopeType {
	case models.ScopeAgent:
		return s.requireAgent(w, r, scopeID)
	case models.ScopeSite, models.ScopeClient, models.ScopeGroup:
		return s.requireScope(w, r, scopeType, scopeID)
	case "check":
		_, ok := s.requireCheck(w, r, scopeID, true)
		return ok
	case "policy":
		return s.requirePolicy(w, r, scopeID, true)
	default:
		return false
	}
}

func (s *Server) listAlertSuppressions(w http.ResponseWriter, r *http.Request) {
	uid := s.scopeUserID(r)
	activeOnly := r.URL.Query().Get("active") != "false"
	rows, err := s.store.ListAlertSuppressions(r.Context(), uid, uid != "", activeOnly)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"suppressions": rows})
}

func (s *Server) createAlertSuppression(w http.ResponseWriter, r *http.Request) {
	var sup models.AlertSuppression
	if err := decode(r, &sup); err != nil || !validSuppressionScope(sup.ScopeType) ||
		!oneOf(sup.Kind, models.SuppressionSilence, models.SuppressionMaintenance) {
		writeErr(w, http.StatusBadRequest, "kind and scope are required")
		return
	}
	if _, err := uuid.Parse(sup.ScopeID); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid suppression scope")
		return
	}
	// Captured before the scope is authorized and stored as captured: a device
	// attached to the check, or a policy attachment added, after this point was
	// never authorized and is not covered.
	snapshot, snapshotErr := s.store.SuppressionSnapshot(r.Context(), &sup)
	if !s.requireSuppressionScope(w, r, sup.ScopeType, sup.ScopeID) {
		return
	}
	if snapshotErr != nil {
		writeErr(w, httpStatusFor(snapshotErr), snapshotErr.Error())
		return
	}
	// What was authorized is what the second look sees: had the check gained
	// or lost an attachment in between (a policy detached, a device moved off
	// it), the first snapshot could cover something this caller was never
	// authorized for. Refuse and let them try again.
	if again, err := s.store.SuppressionSnapshot(r.Context(), &sup); err != nil || !snapshot.Same(again) {
		writeErr(w, http.StatusConflict, "what this silence covers changed while it was being made; try again")
		return
	}
	sup.Snapshot = snapshot
	if snapshot != nil && sup.ScopeType == models.ScopeAgent {
		if since, ok := snapshot.Agents[sup.ScopeID]; ok {
			sup.MonitoringScopeSince = &since
		}
	}
	now := time.Now()
	if sup.StartsAt.IsZero() {
		sup.StartsAt = now
	}
	sup.Reason = strings.TrimSpace(sup.Reason)
	if !sup.EndsAt.After(now) || !sup.EndsAt.After(sup.StartsAt) ||
		sup.EndsAt.After(now.AddDate(1, 0, 0)) || len(sup.Reason) > 1000 {
		writeErr(w, http.StatusBadRequest, "ends_at must be in the future, follow starts_at, be at most one year away, and reason at most 1000 characters")
		return
	}
	sup.CreatedBy = actorOf(r)
	if err := s.store.CreateAlertSuppression(r.Context(), &sup); err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	_ = s.store.AddAudit(r.Context(), actorOf(r), "alert.suppression.create", sup.ID,
		alertAuditDetail(map[string]any{"kind": sup.Kind, "scope_type": sup.ScopeType, "scope_id": sup.ScopeID, "ends_at": sup.EndsAt}))
	writeJSON(w, http.StatusCreated, &sup)
}

func (s *Server) cancelAlertSuppression(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	uid := s.scopeUserID(r)
	rows, err := s.store.ListAlertSuppressions(r.Context(), uid, uid != "", false)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var found *models.AlertSuppression
	for i := range rows {
		if rows[i].ID == id {
			found = &rows[i]
			break
		}
	}
	if found == nil {
		writeErr(w, http.StatusNotFound, "suppression not found")
		return
	}
	// An unrestricted administrator may also clean up a stale rule whose target
	// was deleted. Restricted users still need control of the complete scope,
	// not merely visibility of one affected device.
	if s.scopeUserID(r) != "" && !s.requireSuppressionScope(w, r, found.ScopeType, found.ScopeID) {
		return
	}
	if err := s.store.CancelAlertSuppression(r.Context(), id, actorOf(r)); err != nil {
		writeErr(w, httpStatusFor(err), err.Error())
		return
	}
	_ = s.store.AddAudit(r.Context(), actorOf(r), "alert.suppression.cancel", id, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "canceled"})
}
