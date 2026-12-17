package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/p1ngu/rmm/internal/models"
)

// CheckFailureTasks returns the enabled tasks that run when checkID fails. An
// AI proposal counts only once a person accepted it.
func (s *Store) CheckFailureTasks(ctx context.Context, checkID string) ([]models.Task, error) {
	return s.queryTasks(ctx, `SELECT `+taskCols+` FROM tasks t
		WHERE t.enabled AND (t.proposed_by='' OR t.approved_by<>'') AND t.schedule_kind=$2
		  AND EXISTS (SELECT 1 FROM task_check_triggers tr WHERE tr.task_id=t.id AND tr.check_id=$1)
		ORDER BY t.created_at, t.id`, checkID, models.ScheduleCheckFailure)
}

// CheckLastRunTimedOut reports whether the latest finished run of a check on
// a device ended in a timeout that counted as a failure: the server found no
// result by the deadline, or the agent stopped the run at the check's timeout
// (including legacy agents that do not echo an execution id).
// A task that runs on check failure does not start for one.
func (s *Store) CheckLastRunTimedOut(ctx context.Context, checkID, agentID string) (bool, error) {
	var timedOut bool
	err := s.pool.QueryRow(ctx, `SELECT
		COALESCE((SELECT last_timed_out FROM check_states WHERE check_id=$1 AND agent_id=$2), false)
		OR COALESCE((
			SELECT timeout_effect=$3 FROM check_executions
			WHERE check_id=$1 AND agent_id=$2 AND status IN ($4, $5)
			ORDER BY dispatched_at DESC LIMIT 1), false)`,
		checkID, agentID, models.TimeoutEffectCounted,
		models.CheckExecutionCompleted, models.CheckExecutionTimedOut).Scan(&timedOut)
	return timedOut, err
}

// CheckTriggerTasks returns every on_check_failure task linked to checkID
// (enabled or disabled), for authorization checks when expanding a check's scope.
func (s *Store) CheckTriggerTasks(ctx context.Context, checkID string) ([]models.Task, error) {
	return s.queryTasks(ctx, `SELECT `+taskCols+` FROM tasks t
		WHERE t.schedule_kind=$2
		  AND EXISTS (SELECT 1 FROM task_check_triggers tr WHERE tr.task_id=t.id AND tr.check_id=$1)
		ORDER BY t.created_at, t.id`, checkID, models.ScheduleCheckFailure)
}

// CheckRunClaim asks to run a task for a check that failed on a device.
type CheckRunClaim struct {
	TaskID, TaskName, CheckID, AgentID string
	Alert                              *models.Alert
	CheckName, CheckType, CheckStatus  string
	CheckOutput                        string
	CooldownSec, MaxRuns               int
}

const checkRunCols = `id, task_id, check_id, agent_id, alert_id, job_id, outcome, detail,
	check_name, check_type, check_status, check_output, created_at`

func scanCheckRun(row pgx.Row) (*models.TaskCheckRun, error) {
	var r models.TaskCheckRun
	err := row.Scan(&r.ID, &r.TaskID, &r.CheckID, &r.AgentID, &r.AlertID, &r.JobID, &r.Outcome, &r.Detail,
		&r.CheckName, &r.CheckType, &r.CheckStatus, &r.CheckOutput, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ClaimCheckRun makes the one decision for a task and an alert. It returns
// the new decision, started or limit, and true; the earlier decision and
// false when the alert already has one, so a retried check state starts
// nothing; or nil and false when the last run for the same check on the same
// device started less than the cooldown ago, which leaves the decision to a
// later result. A limit decision is written to the alert's timeline here; a
// started one is written when its job exists (FinishCheckRun).
func (s *Store) ClaimCheckRun(ctx context.Context, c CheckRunClaim) (*models.TaskCheckRun, bool, error) {
	if c.Alert == nil {
		return nil, false, fmt.Errorf("check run claim without an alert")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// One decision at a time per (task, agent), so two checks linked to the
	// same task failing together on one device cannot overlap runs, and so the
	// cooldown and 24-hour count see every prior decision.
	lock := "task-check-run:" + c.TaskID + ":" + c.AgentID
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lock); err != nil {
		return nil, false, err
	}
	// Re-check live alert status, device scope continuity, task eligibility,
	// and in-flight jobs under the lock so a concurrent suppression, resolve,
	// device move, or sibling check cannot slip past.
	var alertStatus string
	var alertScopeSince *time.Time
	if err := tx.QueryRow(ctx, `SELECT status, agent_monitoring_scope_since FROM alerts WHERE id=$1 FOR SHARE`,
		c.Alert.ID).Scan(&alertStatus, &alertScopeSince); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if alertStatus == models.AlertSuppressed || alertStatus == models.AlertResolved {
		return nil, false, nil
	}
	var revokedAt *time.Time
	var agentScopeSince *time.Time
	if err := tx.QueryRow(ctx, `SELECT revoked_at, monitoring_scope_since FROM agents WHERE id=$1 FOR SHARE`,
		c.AgentID).Scan(&revokedAt, &agentScopeSince); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if revokedAt != nil {
		return nil, false, nil
	}
	if alertScopeSince != nil && (agentScopeSince == nil || !agentScopeSince.Equal(*alertScopeSince)) {
		return nil, false, nil
	}
	var stillEligible bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM tasks t
		JOIN task_check_triggers tr ON tr.task_id=t.id AND tr.check_id=$2
		WHERE t.id=$1 AND t.enabled AND (t.proposed_by='' OR t.approved_by<>'') AND t.schedule_kind=$3
	)`, c.TaskID, c.CheckID, models.ScheduleCheckFailure).Scan(&stillEligible); err != nil {
		return nil, false, err
	}
	if !stillEligible {
		return nil, false, nil
	}
	var active bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM jobs WHERE task_id=$1 AND agent_id=$2
		     AND status IN ('pending','sent','running')
		     AND updated_at > now() - make_interval(secs => GREATEST(timeout_sec, $3) + $4))`,
		c.TaskID, c.AgentID, models.DefaultJobTimeoutSec, int(taskRunResultMargin/time.Second)).Scan(&active); err != nil {
		return nil, false, err
	}
	if active {
		return nil, false, nil
	}
	earlier, err := scanCheckRun(tx.QueryRow(ctx, `SELECT `+checkRunCols+` FROM task_check_runs
		WHERE task_id=$1 AND alert_id=$2`, c.TaskID, c.Alert.ID))
	if err == nil {
		return earlier, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, false, err
	}
	var cooling bool
	var recent int
	// Cooldown applies across all prior decisions (started, limit, failed) so
	// a capped or broken task cannot flood alert_events or audit_log on a
	// flapping check; the 24-hour cap counts only started runs.
	if err := tx.QueryRow(ctx, `SELECT
		COALESCE(bool_or(created_at > now() - make_interval(secs => $4)), false),
		count(*) FILTER (WHERE outcome=$5 AND created_at > now() - interval '24 hours')
		FROM task_check_runs
		WHERE task_id=$1 AND check_id=$2 AND agent_id=$3
		  AND created_at > now() - interval '24 hours' - make_interval(secs => $4)`,
		c.TaskID, c.CheckID, c.AgentID, c.CooldownSec, models.CheckRunStarted).Scan(&cooling, &recent); err != nil {
		return nil, false, err
	}
	if cooling {
		return nil, false, nil
	}
	outcome, detail := models.CheckRunStarted, ""
	if recent >= c.MaxRuns {
		outcome = models.CheckRunLimit
		detail = fmt.Sprintf("It already ran %d times in 24 hours for this check on this device.", recent)
	}
	run, err := scanCheckRun(tx.QueryRow(ctx, `INSERT INTO task_check_runs (
		id, task_id, check_id, agent_id, alert_id, outcome, detail,
		check_name, check_type, check_status, check_output
	) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING `+checkRunCols,
		newID(), c.TaskID, c.CheckID, c.AgentID, c.Alert.ID, outcome, detail,
		c.CheckName, c.CheckType, c.CheckStatus, c.CheckOutput))
	if err != nil {
		return nil, false, err
	}
	if outcome == models.CheckRunLimit {
		if err := addAlertEvent(ctx, tx, c.Alert.ID, models.AlertEventTaskRun, "system", c.Alert.Severity,
			fmt.Sprintf("Task %q did not start: %s", c.TaskName, detail), nil,
			checkRunEventMetadata(run, c.TaskName), time.Now()); err != nil {
			return nil, false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, err
	}
	return run, true, nil
}

func checkRunEventMetadata(run *models.TaskCheckRun, taskName string) map[string]any {
	return map[string]any{"run_id": run.ID, "task_id": run.TaskID, "task_name": taskName,
		"job_id": run.JobID, "outcome": run.Outcome}
}

// CreateJobForCheckRun inserts the remediation job (marked requires_check_vars)
// and links it to its started task_check_runs row in a single transaction, so
// DispatchPending can never observe an unlinked pending check-failure job.
func (s *Store) CreateJobForCheckRun(ctx context.Context, j *models.Job, runID string) (*models.Job, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	j.ID = newID()
	j.RequiresCheckVars = true
	timeoutSec := j.TimeoutSec
	if timeoutSec == 0 {
		timeoutSec = models.DefaultJobTimeoutSec
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO jobs (id, agent_id, type, description, shell, script, timeout_sec, execution_mode, status, requires_approval, created_by, task_id, batch_id,
		   approved_by, autonomy, script_id, params, variables, script_signature, script_param_defs, script_var_names, requires_check_vars)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`,
		j.ID, j.AgentID, j.Type, j.Description, j.Shell, j.Script, timeoutSec, models.StoredExecutionMode(j.ExecutionMode), j.Status, j.RequiresApproval, j.CreatedBy, j.TaskID, j.BatchID,
		j.ApprovedBy, j.Autonomy, j.ScriptID, jobParamsJSON(j.Params), jobVariablesJSON(j.Variables), j.ScriptSignature, jobParamDefsJSON(j.ScriptParamDefs), jobVariablesJSON(j.ScriptVarNames), true); err != nil {
		return nil, err
	}
	tag, err := tx.Exec(ctx, `UPDATE task_check_runs SET job_id=$2 WHERE id=$1 AND outcome=$3 AND job_id IS NULL`,
		runID, j.ID, models.CheckRunStarted)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	created, err := scanJob(tx.QueryRow(ctx, `SELECT `+jobCols+` FROM jobs WHERE id=$1`, j.ID))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return created, nil
}

// LinkCheckRunJob records the job a started run created. The job's dispatch
// reads the check's variables through it (CheckRunForJob), so the link is
// written before the job is sent.
func (s *Store) LinkCheckRunJob(ctx context.Context, runID, jobID string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE task_check_runs SET job_id=$2 WHERE id=$1 AND outcome=$3`,
		runID, jobID, models.CheckRunStarted)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// FinishCheckRun writes a started run to the alert's timeline, with its job,
// or turns it into failed when its job could not be created.
func (s *Store) FinishCheckRun(ctx context.Context, run *models.TaskCheckRun, taskName, severity, failure string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	message := fmt.Sprintf("Task %q started.", taskName)
	if failure != "" {
		failure = truncateRunes(failure, 500)
		updated, err := scanCheckRun(tx.QueryRow(ctx, `UPDATE task_check_runs SET outcome=$2, detail=$3
			WHERE id=$1 RETURNING `+checkRunCols, run.ID, models.CheckRunFailed, failure))
		if err != nil {
			return err
		}
		run = updated
		message = fmt.Sprintf("Task %q could not start: %s", taskName, failure)
	} else {
		current, err := scanCheckRun(tx.QueryRow(ctx, `SELECT `+checkRunCols+` FROM task_check_runs WHERE id=$1`, run.ID))
		if err != nil {
			return err
		}
		run = current
	}
	if err := addAlertEvent(ctx, tx, run.AlertID, models.AlertEventTaskRun, "system", severity,
		message, nil, checkRunEventMetadata(run, taskName), time.Now()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CheckRunForJob returns the run that created a job, or ErrNotFound for a
// job no check failure started.
func (s *Store) CheckRunForJob(ctx context.Context, jobID string) (*models.TaskCheckRun, error) {
	return scanCheckRun(s.pool.QueryRow(ctx, `SELECT `+checkRunCols+` FROM task_check_runs WHERE job_id=$1`, jobID))
}

// TaskTriggerAttachmentsByCheck returns the linked check IDs of a task and the
// attachments of each check individually. Keeping checks separate preserves
// checks with zero attachments ("Not in use"), which only an unrestricted
// administrator may manage.
func (s *Store) TaskTriggerAttachmentsByCheck(ctx context.Context, taskID string) ([]string, map[string][]models.Attachment, error) {
	ids, err := s.taskTriggerCheckIDs(ctx, taskID)
	if err != nil || len(ids) == 0 {
		return ids, map[string][]models.Attachment{}, err
	}
	byID, err := checkAttachmentKind.load(ctx, s.pool, ids, false)
	if err != nil {
		return nil, nil, err
	}
	return ids, byID, nil
}

// CheckAttachmentsByID loads attachments for each check ID in ids.
func (s *Store) CheckAttachmentsByID(ctx context.Context, ids []string) (map[string][]models.Attachment, error) {
	if len(ids) == 0 {
		return map[string][]models.Attachment{}, nil
	}
	return checkAttachmentKind.load(ctx, s.pool, ids, false)
}

// TaskTriggerAttachments returns the flattened attachments of the checks a task
// runs for. Callers deciding write authorization must use
// TaskTriggerAttachmentsByCheck so an unattached check is never hidden.
func (s *Store) TaskTriggerAttachments(ctx context.Context, taskID string) ([]models.Attachment, error) {
	ids, byID, err := s.TaskTriggerAttachmentsByCheck(ctx, taskID)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	var out []models.Attachment
	for _, id := range ids {
		out = append(out, byID[id]...)
	}
	return out, nil
}

func (s *Store) taskTriggerCheckIDs(ctx context.Context, taskID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT check_id::text FROM task_check_triggers WHERE task_id=$1 ORDER BY check_id`, taskID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// AgentIDsForTaskTriggers resolves every device a task that runs on check
// failure could run on: wherever one of its checks applies.
func (s *Store) AgentIDsForTaskTriggers(ctx context.Context, taskID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id::text FROM agents a
		WHERE a.revoked_at IS NULL AND EXISTS (
			SELECT 1 FROM task_check_triggers tr JOIN checks c ON c.id=tr.check_id
			WHERE tr.task_id=$1 AND `+checkReachesSQL("c", "a")+`)
		ORDER BY a.hostname, a.id`, taskID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
