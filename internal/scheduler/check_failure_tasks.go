package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/scriptvars"
	"github.com/p1ngu/rmm/internal/store"
)

// runCheckFailureTasks starts the tasks linked to a check that is failing on
// a device (issue #350), each at most once for the alert. It runs after the
// alert observation, on every failing result, and decides nothing while:
//   - the alert is suppressed (a maintenance window or a silence);
//   - the check is only in warning, unless the task also runs on warning;
//   - the check's latest run was a timeout;
//   - the check no longer applies to the device;
//   - a run of the task may still be going on the device;
//   - the task's last run for this check on this device started less than its
//     cooldown ago (a later result decides).
//
// The decision is stored once per task and alert (ClaimCheckRun), which is
// what lets a retried check state run this again without starting the task
// twice. A run over the task's 24-hour limit is recorded and not started.
func (s *Scheduler) runCheckFailureTasks(ctx context.Context, check *models.Check, agentID string, state *models.CheckState, alert *models.Alert) error {
	if alert == nil || alert.Status == models.AlertSuppressed || alert.Status == models.AlertResolved {
		return nil
	}
	if state.Status != models.CheckFailing && state.Status != models.CheckWarning {
		return nil
	}
	if models.IsServerRule(check.Type) {
		return nil
	}
	tasks, err := s.store.CheckFailureTasks(ctx, check.ID)
	if err != nil {
		return fmt.Errorf("tasks for check %s: %w", check.ID, err)
	}
	eligible := tasks[:0]
	for _, t := range tasks {
		if state.Status == models.CheckFailing || t.TriggerOnWarning {
			eligible = append(eligible, t)
		}
	}
	if len(eligible) == 0 {
		return nil
	}
	if state.LastTimedOut {
		return nil
	}
	timedOut, err := s.store.CheckLastRunTimedOut(ctx, check.ID, agentID)
	if err != nil {
		return err
	}
	if timedOut {
		return nil
	}
	applies, err := s.store.CheckAppliesToAgent(ctx, check.ID, agentID)
	if err != nil {
		return err
	}
	if !applies {
		return nil
	}
	for i := range eligible {
		if err := s.runCheckFailureTask(ctx, &eligible[i], check, agentID, state, alert); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scheduler) runCheckFailureTask(ctx context.Context, t *models.Task, check *models.Check, agentID string, state *models.CheckState, alert *models.Alert) error {
	active, err := s.store.HasActiveTaskJob(ctx, t.ID, agentID)
	if err != nil {
		return err
	}
	if active {
		return nil
	}
	run, decided, err := s.store.ClaimCheckRun(ctx, store.CheckRunClaim{
		TaskID: t.ID, TaskName: t.Name, CheckID: check.ID, AgentID: agentID, Alert: alert,
		CheckName: check.Name, CheckType: check.Type, CheckStatus: state.Status,
		CheckOutput: scriptvars.OneLine(state.LastOutput, scriptvars.MaxCheckOutputVar),
		CooldownSec: t.TriggerCooldownSec, MaxRuns: t.TriggerMaxRuns,
	})
	if err != nil {
		return fmt.Errorf("claim check run for task %s: %w", t.ID, err)
	}
	if !decided {
		return nil // cooling down, or the alert already has its decision
	}
	if run.Outcome == models.CheckRunLimit {
		s.auditCheckRun(ctx, t, run, "")
		return nil
	}
	shell, script := t.Shell, t.Script
	var library *models.Script
	var failure string
	if t.ScriptID != nil {
		sc, err := s.store.GetScript(ctx, *t.ScriptID)
		if err != nil {
			failure = "its library script could not be loaded: " + err.Error()
		} else {
			library = sc
			shell, script = sc.Shell, sc.Body
		}
	}
	if failure == "" {
		tid := t.ID
		job, err := s.jobs.RunForCheckRun(ctx, agentID, shell, script, "task: "+t.Name, &tid, t.TimeoutSec, t.ExecutionMode, library, run.ID)
		if err != nil {
			failure = err.Error()
		} else {
			run.JobID = &job.ID
		}
	}
	if failure != "" {
		log.Printf("scheduler: task %s for check %s on %s did not start: %s", t.ID, check.ID, agentID, failure)
	}
	if err := s.store.FinishCheckRun(ctx, run, t.Name, alert.Severity, failure); err != nil {
		s.recordError("record check run "+run.ID, err)
	}
	s.auditCheckRun(ctx, t, run, failure)
	return nil
}

// auditCheckRun writes the decision to the audit log as the scheduler's.
func (s *Scheduler) auditCheckRun(ctx context.Context, t *models.Task, run *models.TaskCheckRun, failure string) {
	outcome, detail := run.Outcome, run.Detail
	if failure != "" {
		outcome, detail = models.CheckRunFailed, failure
	}
	body, _ := json.Marshal(map[string]any{
		"agent": run.AgentID, "check": run.CheckID, "check_name": run.CheckName,
		"check_status": run.CheckStatus, "alert": run.AlertID, "job": run.JobID,
		"outcome": outcome, "detail": detail, "task_name": t.Name, "automatic": true,
	})
	if err := s.store.AddAudit(ctx, "scheduler", "task.check_failure_run", t.ID, body); err != nil {
		s.recordError("audit check run "+run.ID, err)
	}
}
