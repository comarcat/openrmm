package store

import (
	"context"
	"encoding/json"
	"sort"
	"time"
	"unicode/utf8"
)

// Device history (docs/29-device-history.md).
//
// A device's History tab is one timeline read from several records, each of
// which already keeps its own past:
//
//   - device_events: OS patch results, failed patch scans, restarts, agent
//     version changes, online/offline (migration 055)
//   - jobs: scripts and scheduled task runs
//   - alert_events: alerts opened, reopened and resolved on the device
//   - audit_log: what people asked of the device (patch installs and scans,
//     restarts, remote sessions, renames, moves, role changes, revocation)
//
// Nothing is copied between them; the history is assembled when it is read.

// History categories. The API offers only those the caller may see.
const (
	HistoryUpdates    = "updates"    // OS patch results, scans and requests
	HistoryScripts    = "scripts"    // scripts and device queries run by hand
	HistoryTasks      = "tasks"      // scheduled task runs
	HistoryAlerts     = "alerts"     // alerts opened and resolved
	HistoryRemote     = "remote"     // remote sessions
	HistoryDevice     = "device"     // restarts, agent updates, renames, moves, role, revocation
	HistoryConnection = "connection" // online / offline
)

// HistoryCategories lists every category, in display order.
var HistoryCategories = []string{HistoryUpdates, HistoryScripts, HistoryTasks, HistoryAlerts, HistoryRemote, HistoryDevice, HistoryConnection}

// History outcomes.
const (
	OutcomeOK      = "ok"
	OutcomeFailed  = "failed"
	OutcomeWarning = "warning"
	OutcomePending = "pending"
	OutcomeInfo    = "info"
)

// DeviceHistoryItem is one entry of a device's timeline.
type DeviceHistoryItem struct {
	ID        string         `json:"id"`
	At        time.Time      `json:"at"`
	Category  string         `json:"category"`
	Kind      string         `json:"kind"`    // patch_failed, job, alert_opened, audit action (patch.install) …
	Outcome   string         `json:"outcome"` // ok | failed | warning | pending | info
	Title     string         `json:"title,omitempty"`
	Actor     string         `json:"actor,omitempty"`
	ActorName string         `json:"actor_name,omitempty"`
	Detail    map[string]any `json:"detail,omitempty"`
}

// DeviceHistoryQuery selects a page of a device's history.
type DeviceHistoryQuery struct {
	AgentID      string
	ScopeUserID  string          // Empty for unrestricted readers.
	Before       time.Time       // with BeforeID, the last entry of the previous page; zero means now
	BeforeID     string          // that entry's id: entries at Before sort after it by id
	Limit        int             // 1–200
	Categories   map[string]bool // which categories to include
	ProblemsOnly bool            // only failures and alerts raised
	Audit        bool            // include what comes from the audit log
}

// historyAuditActions are the audit entries, about one device, that its
// history shows, with their category. Everything else in the audit log is
// either about something else or already shown from its own record (a job's
// approval is on the job).
var historyAuditActions = map[string]string{
	"patch.install":            HistoryUpdates,
	"patch.scan":               HistoryUpdates,
	"reboot":                   HistoryDevice,
	"device.enrolled":          HistoryDevice,
	"device.update":            HistoryDevice,
	"device.move":              HistoryDevice,
	"device.role":              HistoryDevice,
	"device.revoke":            HistoryDevice,
	"device.credential_rotate": HistoryDevice,
	"remote.start":             HistoryRemote,
}

const (
	historyTextLimit   = 4000 // bytes of an error or detail kept per entry
	historyOutputTail  = 600  // bytes of a failed job's output shown in the timeline
	maxHistoryPageSize = 200
)

// truncateEventText bounds the text a device reports before it is kept in
// its history.
func truncateEventText(s string) string {
	if len(s) <= historyTextLimit {
		return s
	}
	cut := historyTextLimit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// tailText is the end of a job's output: where the error usually is.
func tailText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := len(s) - n
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return "…" + s[cut:]
}

// DeviceHistory returns up to q.Limit entries that come after (q.Before,
// q.BeforeID), newest first, and whether there are more. Entries are ordered
// by time and then id, so entries written in one transaction, which share a
// timestamp, page without loss.
func (s *Store) DeviceHistory(ctx context.Context, q DeviceHistoryQuery) ([]DeviceHistoryItem, bool, error) {
	if q.Limit <= 0 || q.Limit > maxHistoryPageSize {
		q.Limit = 50
	}
	if q.Before.IsZero() {
		q.Before = time.Now().Add(time.Minute)
	}
	var all []DeviceHistoryItem
	add := func(items []DeviceHistoryItem, err error) error {
		if err != nil {
			return err
		}
		all = append(all, items...)
		return nil
	}
	// Each source is read one entry past the page, which is how the page knows
	// whether anything follows it.
	limit := q.Limit
	q.Limit++
	if err := add(s.historyDeviceEvents(ctx, q)); err != nil {
		return nil, false, err
	}
	if q.Categories[HistoryScripts] || q.Categories[HistoryTasks] {
		if err := add(s.historyJobs(ctx, q)); err != nil {
			return nil, false, err
		}
	}
	if q.Categories[HistoryAlerts] {
		if err := add(s.historyAlerts(ctx, q)); err != nil {
			return nil, false, err
		}
	}
	if q.Audit && q.ScopeUserID == "" && !q.ProblemsOnly {
		if err := add(s.historyAudit(ctx, q)); err != nil {
			return nil, false, err
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].At.Equal(all[j].At) {
			return all[i].ID > all[j].ID
		}
		return all[i].At.After(all[j].At)
	})
	if len(all) > limit {
		return all[:limit], true, nil
	}
	return all, false, nil
}

func deviceEventCategory(kind string) string {
	switch kind {
	case "patch_installed", "patch_failed", "patch_scan_failed":
		return HistoryUpdates
	case "online", "offline":
		return HistoryConnection
	default:
		return HistoryDevice
	}
}

func (s *Store) historyDeviceEvents(ctx context.Context, q DeviceHistoryQuery) ([]DeviceHistoryItem, error) {
	var kinds []string
	for _, k := range []string{"patch_installed", "patch_failed", "patch_scan_failed", "restarted", "agent_updated", "online", "offline"} {
		if !q.Categories[deviceEventCategory(k)] {
			continue
		}
		if q.ProblemsOnly && k != "patch_failed" && k != "patch_scan_failed" {
			continue
		}
		kinds = append(kinds, k)
	}
	if len(kinds) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text, kind, title, detail, created_at FROM device_events
		WHERE agent_id=$1 AND (created_at < $2 OR (created_at = $2 AND 'event:' || id::text < $5)) AND kind = ANY($3)
		ORDER BY created_at DESC, id::text DESC LIMIT $4`, q.AgentID, q.Before, kinds, q.Limit, q.BeforeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeviceHistoryItem
	for rows.Next() {
		var (
			it     DeviceHistoryItem
			detail []byte
		)
		if err := rows.Scan(&it.ID, &it.Kind, &it.Title, &detail, &it.At); err != nil {
			return nil, err
		}
		it.ID = "event:" + it.ID
		it.Category = deviceEventCategory(it.Kind)
		switch it.Kind {
		case "patch_failed", "patch_scan_failed":
			it.Outcome = OutcomeFailed
		case "patch_installed":
			it.Outcome = OutcomeOK
		default:
			it.Outcome = OutcomeInfo
		}
		_ = json.Unmarshal(detail, &it.Detail)
		if len(it.Detail) == 0 {
			it.Detail = nil
		}
		it.Actor = "system"
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) historyJobs(ctx context.Context, q DeviceHistoryQuery) ([]DeviceHistoryItem, error) {
	rows, err := s.pool.Query(ctx, `SELECT j.id::text, j.type, j.description, j.status, j.exit_code,
			j.task_id::text, j.created_by,
			COALESCE((SELECT u.username FROM users u WHERE u.id::text =
				COALESCE(substring(j.created_by from '^(?:ai|mcp):([0-9a-f-]{36})$'), j.created_by)), ''),
			CASE WHEN j.status = 'failed' OR (j.exit_code IS NOT NULL AND j.exit_code <> 0)
				THEN right(CASE WHEN j.stderr <> '' THEN j.stderr ELSE j.stdout END, $8) ELSE '' END,
			j.created_at, j.updated_at
		FROM jobs j
		WHERE j.agent_id = $1 AND (j.created_at < $2 OR (j.created_at = $2 AND 'job:' || j.id::text < $7))
		  AND ( ($3 AND j.task_id IS NULL) OR ($4 AND j.task_id IS NOT NULL) )
		  AND (NOT $5 OR j.status = 'failed' OR (j.exit_code IS NOT NULL AND j.exit_code <> 0))
		ORDER BY j.created_at DESC, j.id::text DESC LIMIT $6`,
		q.AgentID, q.Before, q.Categories[HistoryScripts], q.Categories[HistoryTasks],
		q.ProblemsOnly, q.Limit, q.BeforeID, historyOutputTail+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeviceHistoryItem
	for rows.Next() {
		var (
			id, typ, desc, status, createdBy, createdByName, output string
			exitCode                                                *int
			taskID                                                  *string
			createdAt, updatedAt                                    time.Time
		)
		if err := rows.Scan(&id, &typ, &desc, &status, &exitCode, &taskID,
			&createdBy, &createdByName, &output, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		it := DeviceHistoryItem{ID: "job:" + id, At: createdAt, Kind: "job", Title: desc, Actor: createdBy, ActorName: createdByName}
		detail := map[string]any{"job_id": id, "status": status, "type": typ, "finished_at": updatedAt}
		if taskID != nil {
			it.Category = HistoryTasks
			detail["task_id"] = *taskID
		} else {
			it.Category = HistoryScripts
		}
		if exitCode != nil {
			detail["exit_code"] = *exitCode
		}
		switch {
		case status == "failed" || (exitCode != nil && *exitCode != 0):
			it.Outcome = OutcomeFailed
		case status == "completed":
			it.Outcome = OutcomeOK
		case status == "rejected":
			it.Outcome = OutcomeInfo
		default:
			it.Outcome = OutcomePending
		}
		if output != "" {
			detail["output_tail"] = tailText(output, historyOutputTail)
		}
		it.Detail = detail
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) historyAlerts(ctx context.Context, q DeviceHistoryQuery) ([]DeviceHistoryItem, error) {
	args := []any{q.AgentID, q.Before, q.ProblemsOnly, q.Limit, q.BeforeID}
	scope := alertScopeSQL(&args, q.ScopeUserID, q.ScopeUserID != "")
	rows, err := s.pool.Query(ctx, `SELECT e.id::text, e.event_type, e.actor,
			COALESCE(e.severity, al.severity),
			CASE WHEN e.event_type = 'resolved' THEN al.message ELSE e.message END,
			al.source_type, al.id::text, al.status, e.created_at
		FROM alert_events e JOIN alerts al ON al.id = e.alert_id
		WHERE al.agent_id = $1 AND (e.created_at < $2 OR (e.created_at = $2 AND 'alert:' || e.id::text < $5))
		  AND e.event_type IN ('opened', 'reopened', 'resolved')
		  AND (NOT $3 OR e.event_type IN ('opened', 'reopened'))`+scope+`
		ORDER BY e.created_at DESC, e.id::text DESC LIMIT $4`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeviceHistoryItem
	for rows.Next() {
		var id, eventType, actor, severity, message, source, alertID, alertStatus string
		var at time.Time
		if err := rows.Scan(&id, &eventType, &actor, &severity, &message, &source, &alertID, &alertStatus, &at); err != nil {
			return nil, err
		}
		it := DeviceHistoryItem{
			ID: "alert:" + id, At: at, Category: HistoryAlerts, Kind: "alert_" + eventType,
			Title: message, Actor: actor,
			Detail: map[string]any{"alert_id": alertID, "severity": severity, "source": source, "alert_status": alertStatus},
		}
		switch {
		case eventType == "resolved":
			it.Outcome = OutcomeOK
		case severity == "error":
			it.Outcome = OutcomeFailed
		default:
			it.Outcome = OutcomeWarning
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) historyAudit(ctx context.Context, q DeviceHistoryQuery) ([]DeviceHistoryItem, error) {
	var actions []string
	for action, cat := range historyAuditActions {
		if q.Categories[cat] {
			actions = append(actions, action)
		}
	}
	if len(actions) == 0 {
		return nil, nil
	}
	sort.Strings(actions)
	rows, err := s.pool.Query(ctx, `SELECT id::text, actor, action, created_at FROM audit_log
		WHERE target = $1 AND (created_at < $2 OR (created_at = $2 AND 'audit:' || id::text < $5)) AND action = ANY($3)
		ORDER BY created_at DESC, id::text DESC LIMIT $4`, q.AgentID, q.Before, actions, q.Limit, q.BeforeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeviceHistoryItem
	for rows.Next() {
		var it DeviceHistoryItem
		if err := rows.Scan(&it.ID, &it.Actor, &it.Kind, &it.At); err != nil {
			return nil, err
		}
		it.ID = "audit:" + it.ID
		it.Category = historyAuditActions[it.Kind]
		it.Outcome = OutcomeInfo
		out = append(out, it)
	}
	return out, rows.Err()
}

// PurgeDeviceEvents deletes device events older than the given days. The other
// records in a device's history follow their own retention.
func (s *Store) PurgeDeviceEvents(ctx context.Context, now time.Time, days int) (int64, error) {
	if days <= 0 {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM device_events WHERE created_at < $1`, now.AddDate(0, 0, -days))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
