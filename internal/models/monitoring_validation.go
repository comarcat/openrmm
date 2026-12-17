// Validation for monitoring definitions.
//
// These live beside the models rather than next to the REST handlers because
// there are now two ways into these rows: the console through the API, and the
// AI tools through the store. Validation living in only one of them would let
// the other create a definition the agent cannot run, or one the server would
// silently treat as healthy.
package models

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/google/uuid"

	"github.com/p1ngu/rmm/internal/protocol"
)

func SupportedCheckType(checkType string) bool {
	switch checkType {
	case CheckDiskSpace, CheckMemory, CheckCPULoad,
		CheckPing, CheckWinService, CheckLinuxService, CheckMacService, CheckScript:
		return true
	default:
		return IsServerRule(checkType)
	}
}

func finitePercent(v *float64) bool {
	return v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0) && *v >= 0 && *v <= 100
}

// validateCheck is shared by create/update so API clients cannot create a
// definition the agent cannot run or the server would silently treat healthy.
func ValidateCheck(c *Check) error {
	c.Type = strings.TrimSpace(c.Type)
	c.Name = strings.TrimSpace(c.Name)
	if !SupportedCheckType(c.Type) {
		return fmt.Errorf("unsupported check type %q", c.Type)
	}
	if c.Name == "" || len(c.Name) > 200 {
		return fmt.Errorf("name is required and must be at most 200 characters")
	}
	// The mode applies to script checks only; every other type is built into
	// the agent and runs no script. Those are stored as sandboxed so a console
	// never shows full rights on a check that has none. An empty mode is left
	// for the store: sandboxed on create, the existing one on update.
	if c.ExecutionMode != "" {
		if _, err := NormalizeExecutionMode(c.ExecutionMode); err != nil {
			return err
		}
	}
	if c.Type != CheckScript {
		c.ExecutionMode = ExecSandboxed
	}
	if IsServerRule(c.Type) {
		// The server evaluates these from what it knows: no interval, timeout,
		// thresholds or failure counts of the agent's kind apply. They are
		// pinned so the row still meets the table's constraints.
		cfg, err := ParseServerRuleConfig(c.Type, c.Config)
		if err != nil {
			return err
		}
		if cfg.OverrideParent {
			if len(c.Attachments) == 0 {
				return fmt.Errorf("override_parent requires a Client/Site policy rule")
			}
			for _, a := range c.Attachments {
				if err := a.Validate(); err != nil {
					return err
				}
				if a.PolicyID == nil || a.AgentID != nil {
					return fmt.Errorf("override_parent requires a Client/Site policy rule")
				}
			}
		}
		c.Config = cfg.Raw()
		c.WarnThreshold, c.ErrThreshold = nil, nil
		c.IntervalSec, c.TimeoutSec, c.FailureCount, c.RecoveryCount = 300, 180, 1, 1
		c.Hysteresis, c.CooldownSec = 0, 300
		c.TimeoutPolicy = TimeoutPolicyCount
		return nil
	}
	switch c.TimeoutPolicy {
	case "", TimeoutPolicyCount:
		c.TimeoutPolicy = TimeoutPolicyCount
	case TimeoutPolicyIgnore:
	default:
		return fmt.Errorf("timeout_policy must be count or ignore")
	}
	if c.IntervalSec < 30 || c.IntervalSec > 86400 {
		return fmt.Errorf("interval_sec must be between 30 and 86400")
	}
	if c.TimeoutSec < 5 || c.TimeoutSec > 86400 {
		return fmt.Errorf("timeout_sec must be between 5 and 86400")
	}
	if c.FailureCount < 1 || c.FailureCount > 100 || c.RecoveryCount < 1 || c.RecoveryCount > 100 {
		return fmt.Errorf("failure_count and recovery_count must be between 1 and 100")
	}
	if math.IsNaN(c.Hysteresis) || math.IsInf(c.Hysteresis, 0) || c.Hysteresis < 0 || c.Hysteresis > 100 {
		return fmt.Errorf("hysteresis must be between 0 and 100")
	}
	if c.CooldownSec < 0 || c.CooldownSec > 604800 {
		return fmt.Errorf("cooldown_sec must be between 0 and 604800")
	}
	if len(c.Config) == 0 {
		c.Config = json.RawMessage(`{}`)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(c.Config, &object); err != nil || object == nil {
		return fmt.Errorf("config must be a JSON object")
	}

	if raw, ok := object["override_parent"]; ok && string(raw) != "false" {
		return fmt.Errorf("override_parent is only valid for server rules")
	}
	switch c.Type {
	case CheckDiskSpace, CheckMemory:
		if !finitePercent(c.WarnThreshold) || !finitePercent(c.ErrThreshold) || *c.ErrThreshold >= *c.WarnThreshold {
			return fmt.Errorf("low-water checks require 0-100 thresholds with err_threshold below warn_threshold")
		}
	case CheckCPULoad:
		if !finitePercent(c.WarnThreshold) || !finitePercent(c.ErrThreshold) || *c.ErrThreshold <= *c.WarnThreshold {
			return fmt.Errorf("CPU checks require 0-100 thresholds with err_threshold above warn_threshold")
		}
	case CheckPing:
		var cfg struct {
			Host string `json:"host"`
		}
		if err := json.Unmarshal(c.Config, &cfg); err != nil || strings.TrimSpace(cfg.Host) == "" {
			return fmt.Errorf("ping config.host is required")
		}
		c.WarnThreshold, c.ErrThreshold = nil, nil
	case CheckWinService:
		var cfg struct {
			Service string `json:"service"`
		}
		if err := json.Unmarshal(c.Config, &cfg); err != nil || strings.TrimSpace(cfg.Service) == "" {
			return fmt.Errorf("winservice config.service is required")
		}
		c.WarnThreshold, c.ErrThreshold = nil, nil
	case CheckLinuxService, CheckMacService:
		cfg, err := protocol.NormalizeServiceCheck(c.Type, c.Config)
		if err != nil {
			return err
		}
		c.Config, _ = json.Marshal(cfg)
		c.WarnThreshold, c.ErrThreshold = nil, nil
	case CheckScript:
		var cfg struct {
			Shell               string `json:"shell"`
			Script              string `json:"script"`
			Network             string `json:"network,omitempty"`
			ConstrainedLanguage bool   `json:"constrained_language,omitempty"`
		}
		if err := json.Unmarshal(c.Config, &cfg); err != nil || !SupportedShell(cfg.Shell) {
			return fmt.Errorf("script config.shell is required and must be supported")
		}
		if strings.TrimSpace(cfg.Script) == "" {
			return fmt.Errorf("script config.script is required")
		}
		if cfg.Network != "" && cfg.Network != protocol.SandboxNetworkNone {
			return fmt.Errorf("script config.network must be empty or %q", protocol.SandboxNetworkNone)
		}
		if c.ExecutionMode == ExecElevated && (cfg.Network != "" || cfg.ConstrainedLanguage) {
			return fmt.Errorf("sandbox isolation options (network, constrained_language) require execution_mode %q", ExecSandboxed)
		}
		c.WarnThreshold, c.ErrThreshold = nil, nil
	}
	return nil
}

func ValidateSchedule(t *Task) error {
	tz, err := NormalizeTimezone(t.Timezone)
	if err != nil {
		return err
	}
	t.Timezone = tz
	// An empty mode is left for the store: sandboxed on create, the existing
	// one on update. Anything else must be one of the two modes.
	if t.ExecutionMode != "" {
		if _, err := NormalizeExecutionMode(t.ExecutionMode); err != nil {
			return err
		}
	}
	timeout, err := NormalizeJobTimeout(t.TimeoutSec)
	if err != nil {
		return err
	}
	t.TimeoutSec = timeout
	if t.ScheduleKind == ScheduleCheckFailure {
		return validateCheckTrigger(t)
	}
	if len(t.TriggerCheckIDs) > 0 {
		return fmt.Errorf("trigger_check_ids is only for schedule_kind %q", ScheduleCheckFailure)
	}
	t.TriggerOnWarning = false
	t.TriggerCooldownSec, t.TriggerMaxRuns = DefaultTriggerCooldownSec, DefaultTriggerMaxRuns
	switch t.ScheduleKind {
	case ScheduleInterval:
		if t.IntervalSec <= 0 {
			return fmt.Errorf("interval_sec must be positive")
		}
	case ScheduleDaily:
		if t.RunAtMinute < 0 || t.RunAtMinute > 1439 {
			return fmt.Errorf("run_at_minute out of range")
		}
	case ScheduleWeekly:
		t.DaysOfWeek &= 0x7F // keep the 7 weekday bits (Sun..Sat)
		if t.DaysOfWeek == 0 {
			return fmt.Errorf("weekly schedule needs at least one day of week")
		}
		if len(t.RunAtMinutes) == 0 {
			return fmt.Errorf("weekly schedule needs at least one time of day")
		}
		for _, m := range t.RunAtMinutes {
			if m < 0 || m > 1439 {
				return fmt.Errorf("run_at_minutes out of range")
			}
		}
	default:
		return fmt.Errorf("unknown schedule_kind %q", t.ScheduleKind)
	}
	return nil
}

// validateCheckTrigger checks a task that runs on check failure: it needs at
// least one check, has no targets of its own, and its limits are in range. A
// zero limit takes its default. The checks themselves (that they exist, are
// not server rules and are within the caller's access) are the API's to check.
func validateCheckTrigger(t *Task) error {
	if len(t.Attachments) > 0 {
		return fmt.Errorf("a task that runs on check failure has no targets of its own; it runs where its checks fail")
	}
	seen := make(map[string]bool, len(t.TriggerCheckIDs))
	ids := t.TriggerCheckIDs[:0:0]
	for _, raw := range t.TriggerCheckIDs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		parsed, err := uuid.Parse(raw)
		if err != nil {
			return fmt.Errorf("check id %q is not a valid id", raw)
		}
		id := parsed.String()
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return fmt.Errorf("a task that runs on check failure needs at least one check")
	}
	if len(ids) > MaxTriggerChecks {
		return fmt.Errorf("a task can run for at most %d checks", MaxTriggerChecks)
	}
	t.TriggerCheckIDs = ids
	if t.TriggerCooldownSec == 0 {
		t.TriggerCooldownSec = DefaultTriggerCooldownSec
	}
	if t.TriggerCooldownSec < MinTriggerCooldownSec || t.TriggerCooldownSec > MaxTriggerCooldownSec {
		return fmt.Errorf("trigger_cooldown_sec must be between %d and %d", MinTriggerCooldownSec, MaxTriggerCooldownSec)
	}
	if t.TriggerMaxRuns == 0 {
		t.TriggerMaxRuns = DefaultTriggerMaxRuns
	}
	if t.TriggerMaxRuns < 1 || t.TriggerMaxRuns > MaxTriggerMaxRuns {
		return fmt.Errorf("trigger_max_runs must be between 1 and %d", MaxTriggerMaxRuns)
	}
	t.IntervalSec, t.RunAtMinute, t.DaysOfWeek, t.RunAtMinutes = 0, 0, 0, nil
	return nil
}
