package api

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/p1ngu/rmm/internal/models"
)

// Configuration changes are audited by kind, so the audit log answers who
// created, changed or removed a check, a task, a library script, a policy, a
// client, a site, a department or a device's description and note. An entry
// names the object and, for an edit, which fields changed; it never copies a
// script body, a check's settings or a note, which can hold credentials and
// stay on the object itself.

// auditConfig writes one configuration entry as the caller. Inside a
// configuration transaction s.store is the transaction, so the entry commits
// or rolls back with the change.
func (s *Server) auditConfig(r *http.Request, action, target string, detail map[string]any) {
	b, _ := json.Marshal(detail)
	_ = s.store.AddAudit(r.Context(), actorOf(r), action, target, b)
}

// auditField is one field compared between the object before and after an
// edit. Values are compared as JSON, so pointers, slices and raw settings
// compare by content.
type auditField struct {
	name          string
	before, after any
}

// changedFieldNames lists, in the order given, the fields whose values differ.
func changedFieldNames(fields []auditField) []string {
	changed := []string{}
	for _, f := range fields {
		if !sameAuditValue(f.before, f.after) {
			changed = append(changed, f.name)
		}
	}
	return changed
}

func sameAuditValue(a, b any) bool {
	ab, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(compactAuditJSON(ab), compactAuditJSON(bb))
}

// compactAuditJSON drops insignificant whitespace, so a check's settings saved
// again with other spacing do not count as a change. A raw message is
// marshalled as itself.
func compactAuditJSON(b []byte) []byte {
	var out bytes.Buffer
	if err := json.Compact(&out, b); err != nil {
		return b
	}
	return out.Bytes()
}

// withoutField drops name from a change list: approving a proposal enables
// it, and check.approve or task.approve already records that.
func withoutField(changed []string, name string) []string {
	out := changed[:0]
	for _, c := range changed {
		if c != name {
			out = append(out, c)
		}
	}
	return out
}

// targetsAudit summarizes where a check or task applies: how many targets
// and, when there is one, which.
func targetsAudit(detail map[string]any, atts []models.Attachment) {
	detail["targets"] = len(atts)
	if len(atts) == 1 {
		for k, v := range attachmentAudit(atts[0]) {
			detail[k] = v
		}
	}
}

func checkAuditFields(before, after *models.Check) []auditField {
	return []auditField{
		{"name", before.Name, after.Name},
		{"type", before.Type, after.Type},
		{"config", before.Config, after.Config},
		{"warn_threshold", before.WarnThreshold, after.WarnThreshold},
		{"err_threshold", before.ErrThreshold, after.ErrThreshold},
		{"interval_sec", before.IntervalSec, after.IntervalSec},
		{"failure_count", before.FailureCount, after.FailureCount},
		{"recovery_count", before.RecoveryCount, after.RecoveryCount},
		{"hysteresis", before.Hysteresis, after.Hysteresis},
		{"cooldown_sec", before.CooldownSec, after.CooldownSec},
		{"timeout_sec", before.TimeoutSec, after.TimeoutSec},
		{"timeout_policy", before.TimeoutPolicy, after.TimeoutPolicy},
		{"execution_mode", before.ExecutionMode, after.ExecutionMode},
		{"enabled", before.Enabled, after.Enabled},
	}
}

func checkAuditDetail(c *models.Check) map[string]any {
	detail := map[string]any{"name": c.Name, "type": c.Type, "interval_sec": c.IntervalSec, "enabled": c.Enabled}
	if c.Type == models.CheckScript {
		detail["execution_mode"] = c.ExecutionMode
	}
	targetsAudit(detail, c.Attachments)
	return detail
}

func taskAuditFields(before, after *models.Task) []auditField {
	return []auditField{
		{"name", before.Name, after.Name},
		{"script_id", before.ScriptID, after.ScriptID},
		{"shell", before.Shell, after.Shell},
		{"script", before.Script, after.Script},
		{"schedule_kind", before.ScheduleKind, after.ScheduleKind},
		{"interval_sec", before.IntervalSec, after.IntervalSec},
		{"run_at_minute", before.RunAtMinute, after.RunAtMinute},
		{"days_of_week", before.DaysOfWeek, after.DaysOfWeek},
		{"run_at_minutes", before.RunAtMinutes, after.RunAtMinutes},
		{"timezone", before.Timezone, after.Timezone},
		{"timeout_sec", before.TimeoutSec, after.TimeoutSec},
		{"execution_mode", before.ExecutionMode, after.ExecutionMode},
		{"enabled", before.Enabled, after.Enabled},
		{"trigger_check_ids", before.TriggerCheckIDs, after.TriggerCheckIDs},
		{"trigger_on_warning", before.TriggerOnWarning, after.TriggerOnWarning},
		{"trigger_cooldown_sec", before.TriggerCooldownSec, after.TriggerCooldownSec},
		{"trigger_max_runs", before.TriggerMaxRuns, after.TriggerMaxRuns},
	}
}

func taskAuditDetail(t *models.Task) map[string]any {
	detail := map[string]any{
		"name": t.Name, "shell": t.Shell, "schedule_kind": t.ScheduleKind,
		"timeout_sec": t.TimeoutSec, "execution_mode": t.ExecutionMode, "enabled": t.Enabled,
	}
	if t.ScriptID != nil {
		detail["script_id"] = *t.ScriptID
	}
	if t.ScheduleKind == models.ScheduleCheckFailure {
		detail["trigger_checks"] = len(t.TriggerCheckIDs)
	} else {
		targetsAudit(detail, t.Attachments)
	}
	return detail
}

func scriptAuditFields(before, after *models.Script) []auditField {
	return []auditField{
		{"name", before.Name, after.Name},
		{"description", before.Description, after.Description},
		{"category", before.Category, after.Category},
		{"shell", before.Shell, after.Shell},
		{"body", before.Body, after.Body},
		{"default_args", before.DefaultArgs, after.DefaultArgs},
		{"params", before.Params, after.Params},
		{"variables", before.Variables, after.Variables},
		{"execution_mode", before.ExecutionMode, after.ExecutionMode},
	}
}

func scriptAuditDetail(sc *models.Script) map[string]any {
	return map[string]any{"name": sc.Name, "shell": sc.Shell, "category": sc.Category, "variables": len(sc.Variables), "execution_mode": sc.ExecutionMode}
}
