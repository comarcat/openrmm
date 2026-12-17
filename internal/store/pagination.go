package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/p1ngu/rmm/internal/models"
)

const (
	// DefaultJobListLimit matches the historical ListJobs default when a caller
	// omits ?limit=.
	DefaultJobListLimit = 100
	// MaxListLimit bounds any paginated list endpoint so a single request
	// cannot force unbounded serialization.
	MaxListLimit = 500
	// MaxGroupedJobRows bounds how many expanded job rows a single
	// group_batches=1 page may load into memory. The first matched group is
	// always returned in full so an approval batch is never split in half, and
	// subsequent groups stop once the cumulative row count would exceed this
	// budget; NextOffset advances by the exact number of returned groups.
	MaxGroupedJobRows = 2000
	// MaxListOffset bounds offset-based paging against pathological scans.
	MaxListOffset = 1_000_000
	// MaxSearchQueryLen bounds free-text search inputs (in runes).
	MaxSearchQueryLen = 200
)

// escapeLike escapes SQL LIKE/ILIKE metacharacters (\, %, _) using '\' as the
// escape character so user-typed wildcards match literally.
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// likePattern wraps a trimmed search string in %...% with LIKE metacharacters
// escaped for `ILIKE $n ESCAPE '\'`.
func likePattern(s string) string {
	return "%" + escapeLike(strings.TrimSpace(s)) + "%"
}

// jobColsJ mirrors jobCols for queries aliasing jobs as `j`.
const jobColsJ = `j.id, j.agent_id, j.type, j.description, j.shell, j.script, j.timeout_sec, j.execution_mode, j.status, j.requires_approval,
	j.created_by, j.approved_by, j.task_id, j.batch_id, j.exit_code, j.stdout, j.stderr, j.created_at, j.updated_at,
	j.autonomy, j.script_id, j.params, j.variables, j.script_signature, j.script_param_defs, j.script_var_names, j.requires_check_vars,
	COALESCE((SELECT u.username FROM users u WHERE u.id::text =
		COALESCE(substring(j.created_by from '^(?:ai|mcp):([0-9a-f-]{36})$'), j.created_by)), ''),
	COALESCE((SELECT u.username FROM users u WHERE u.id::text =
		COALESCE(substring(j.approved_by from '^pre-approved by ([0-9a-f-]{36}) \(hash '), j.approved_by)), ''),
	COALESCE((SELECT av.version FROM agents av WHERE av.id = j.agent_id), '')`

// JobListOptions filters and pages ListJobsPage.
type JobListOptions struct {
	ScopeUserID    string // "" = unrestricted principal
	AgentID        string // optional device filter
	Status         string // optional status filter (e.g. "awaiting_approval")
	Query          string // optional case-insensitive search term
	Limit          int    // 1..MaxListLimit (defaults to DefaultJobListLimit when <= 0)
	Offset         int    // >= 0
	GroupBatches   bool   // paginate by logical item (batch_id or standalone job id)
	SkipCounts     bool   // omit the unfiltered all/awaiting badge count query
	MaxGroupedRows int    // optional lower cap for GroupBatches row budget (defaults to MaxGroupedJobRows)
}

// JobListCounts holds scope-filtered job totals for tab badges without status
// or search filters applied.
type JobListCounts struct {
	All      int `json:"all"`
	Awaiting int `json:"awaiting"`
}

// JobListResult is one page of jobs along with exact matching and badge totals.
type JobListResult struct {
	Jobs       []models.Job   `json:"jobs"`
	Total      int            `json:"total"`
	Limit      int            `json:"limit"`
	Offset     int            `json:"offset"`
	NextOffset *int           `json:"next_offset,omitempty"`
	Counts     *JobListCounts `json:"counts,omitempty"`
}

// ListJobsPage lists jobs inside the caller's access scope with optional
// device, status and search filters and deterministic offset pagination.
//
// Scope filtering runs in SQL (agentVisible) before LIMIT/OFFSET so restricted
// users never lose in-scope rows behind newer activity on other tenants'
// devices, and counts/searches never reveal out-of-scope data.
//
// When GroupBatches is true, pagination counts and slices by logical card
// (one shared batch_id or one standalone job) and returns every in-scope job
// of each selected batch matching the active status filter — never a partial
// slice of a batch that could mislead an operator approving a bulk deployment.
// To prevent multi-batch memory amplification, groups stop being added once
// cumulative rows exceed MaxGroupedJobRows (always keeping the first group
// intact) and NextOffset advances by the exact number of returned groups.
func (s *Store) ListJobsPage(ctx context.Context, opts JobListOptions) (*JobListResult, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = DefaultJobListLimit
	}
	if limit > MaxListLimit {
		limit = MaxListLimit
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > MaxListOffset {
		offset = MaxListOffset
	}
	maxGroupedRows := opts.MaxGroupedRows
	if maxGroupedRows <= 0 || maxGroupedRows > MaxGroupedJobRows {
		maxGroupedRows = MaxGroupedJobRows
	}

	// $1 is always the principal's scope user id (NULL when unrestricted) for
	// agentVisible.
	baseArgs := []any{scopeArg(opts.ScopeUserID)}
	baseConds := []string{agentVisible}
	if opts.AgentID != "" {
		baseArgs = append(baseArgs, opts.AgentID)
		baseConds = append(baseConds, fmt.Sprintf("j.agent_id=$%d", len(baseArgs)))
	}
	baseWhere := strings.Join(baseConds, " AND ")

	var counts *JobListCounts
	if !opts.SkipCounts {
		var c JobListCounts
		if err := s.pool.QueryRow(ctx,
			`SELECT count(*), count(*) FILTER (WHERE j.status = 'awaiting_approval')
			 FROM jobs j
			 JOIN agents a ON a.id = j.agent_id
			 WHERE `+baseWhere,
			baseArgs...).Scan(&c.All, &c.Awaiting); err != nil {
			return nil, err
		}
		counts = &c
	}

	statusArgs := append([]any(nil), baseArgs...)
	statusConds := append([]string(nil), baseConds...)
	if opts.Status != "" {
		statusArgs = append(statusArgs, opts.Status)
		statusConds = append(statusConds, fmt.Sprintf("j.status=$%d", len(statusArgs)))
	}
	statusWhere := strings.Join(statusConds, " AND ")

	filterArgs := append([]any(nil), statusArgs...)
	filterConds := append([]string(nil), statusConds...)
	if q := strings.TrimSpace(opts.Query); q != "" {
		filterArgs = append(filterArgs, likePattern(q))
		p := fmt.Sprintf("$%d", len(filterArgs))
		filterConds = append(filterConds, fmt.Sprintf(`(
			j.description ILIKE %[1]s ESCAPE '\'
			OR j.shell ILIKE %[1]s ESCAPE '\'
			OR j.status ILIKE %[1]s ESCAPE '\'
			OR j.created_by ILIKE %[1]s ESCAPE '\'
			OR COALESCE(j.approved_by, '') ILIKE %[1]s ESCAPE '\'
			OR a.hostname ILIKE %[1]s ESCAPE '\'
			OR COALESCE(a.reported_hostname, '') ILIKE %[1]s ESCAPE '\'
			OR COALESCE(a.computer_name, '') ILIKE %[1]s ESCAPE '\'
			OR COALESCE(a.description, '') ILIKE %[1]s ESCAPE '\'
			OR j.id::text ILIKE %[1]s ESCAPE '\'
			OR COALESCE(j.batch_id::text, '') ILIKE %[1]s ESCAPE '\'
			OR EXISTS (
				SELECT 1 FROM users u
				WHERE (u.id::text = COALESCE(substring(j.created_by from '^(?:ai|mcp):([0-9a-f-]{36})$'), j.created_by)
				    OR u.id::text = COALESCE(substring(j.approved_by from '^pre-approved by ([0-9a-f-]{36}) \(hash '), j.approved_by))
				  AND u.username ILIKE %[1]s ESCAPE '\'
			)
		)`, p))
	}
	filterWhere := strings.Join(filterConds, " AND ")

	var total int
	var countSQL string
	if opts.GroupBatches {
		countSQL = `SELECT count(DISTINCT COALESCE(j.batch_id, j.id))
			FROM jobs j
			JOIN agents a ON a.id = j.agent_id
			WHERE ` + filterWhere
	} else {
		countSQL = `SELECT count(*)
			FROM jobs j
			JOIN agents a ON a.id = j.agent_id
			WHERE ` + filterWhere
	}
	if err := s.pool.QueryRow(ctx, countSQL, filterArgs...).Scan(&total); err != nil {
		return nil, err
	}
	if total == 0 || offset >= total {
		return &JobListResult{
			Jobs:   []models.Job{},
			Total:  total,
			Limit:  limit,
			Offset: offset,
			Counts: counts,
		}, nil
	}

	pageArgs := append([]any(nil), filterArgs...)
	pageArgs = append(pageArgs, limit, offset)
	limArg := len(pageArgs) - 1
	offArg := len(pageArgs)

	var listSQL string
	if opts.GroupBatches {
		pageArgs = append(pageArgs, maxGroupedRows)
		maxRowsArg := len(pageArgs)
		// Select the page of logical items (batches + standalone jobs) matching
		// the full filter, size each batch against statusWhere using native UUID
		// indexes (idx_jobs_batch / jobs_pkey), stop adding groups once the
		// cumulative row count exceeds maxGroupedRows (always admitting rn = 1
		// intact so a bulk approval card never splits a batch), and load all
		// in-scope jobs of those selected batches matching statusWhere.
		listSQL = fmt.Sprintf(`
			WITH matched_groups AS (
				SELECT COALESCE(j.batch_id, j.id) AS group_key,
				       (j.batch_id IS NOT NULL) AS is_batch,
				       MAX(j.created_at) AS latest_at,
				       MAX(j.id::text) AS tie_id
				FROM jobs j
				JOIN agents a ON a.id = j.agent_id
				WHERE %s
				GROUP BY 1, 2
				ORDER BY latest_at DESC, tie_id DESC
				LIMIT $%d OFFSET $%d
			),
			sized_groups AS (
				SELECT mg.group_key,
				       mg.is_batch,
				       mg.latest_at,
				       mg.tie_id,
				       ROW_NUMBER() OVER (ORDER BY mg.latest_at DESC, mg.tie_id DESC) AS rn,
				       CASE WHEN mg.is_batch THEN (
				           SELECT count(*)
				           FROM jobs j
				           JOIN agents a ON a.id = j.agent_id
				           WHERE j.batch_id = mg.group_key AND %s
				       ) ELSE 1 END AS row_count
				FROM matched_groups mg
			),
			budgeted_groups AS (
				SELECT group_key, is_batch, latest_at, tie_id, rn,
				       SUM(row_count) OVER (ORDER BY rn) AS cum_rows
				FROM sized_groups
			),
			selected_groups AS (
				SELECT group_key, is_batch, latest_at, tie_id
				FROM budgeted_groups
				WHERE rn = 1 OR cum_rows <= $%d
			),
			selected_jobs AS (
				SELECT j.id AS job_id, sg.latest_at, sg.tie_id
				FROM selected_groups sg
				JOIN jobs j ON j.batch_id = sg.group_key
				JOIN agents a ON a.id = j.agent_id
				WHERE sg.is_batch AND %s
				UNION ALL
				SELECT sg.group_key AS job_id, sg.latest_at, sg.tie_id
				FROM selected_groups sg
				WHERE NOT sg.is_batch
			)
			SELECT %s
			FROM selected_jobs sj
			JOIN jobs j ON j.id = sj.job_id
			ORDER BY sj.latest_at DESC, sj.tie_id DESC, j.created_at DESC, j.id DESC`,
			filterWhere, limArg, offArg, statusWhere, maxRowsArg, statusWhere, jobColsJ)
	} else {
		listSQL = fmt.Sprintf(`
			SELECT %s
			FROM jobs j
			JOIN agents a ON a.id = j.agent_id
			WHERE %s
			ORDER BY j.created_at DESC, j.id DESC
			LIMIT $%d OFFSET $%d`,
			jobColsJ, filterWhere, limArg, offArg)
	}

	rows, err := s.pool.Query(ctx, listSQL, pageArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []models.Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	returned := len(out)
	if opts.GroupBatches {
		seen := make(map[string]struct{}, limit)
		for _, j := range out {
			if j.BatchID != nil && *j.BatchID != "" {
				seen["b:"+*j.BatchID] = struct{}{}
			} else {
				seen["j:"+j.ID] = struct{}{}
			}
		}
		returned = len(seen)
	}
	var nextOffset *int
	if returned > 0 && offset+returned < total && offset+returned <= MaxListOffset {
		n := offset + returned
		nextOffset = &n
	}

	return &JobListResult{
		Jobs:       out,
		Total:      total,
		Limit:      limit,
		Offset:     offset,
		NextOffset: nextOffset,
		Counts:     counts,
	}, nil
}
