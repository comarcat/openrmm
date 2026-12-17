package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/p1ngu/rmm/internal/models"
)

const (
	// MaxPendingRemoteApprovalProposals bounds the open AI/MCP proposal queue
	// to prevent flooding by an automated client.
	MaxPendingRemoteApprovalProposals = 100
	remoteApprovalProposalLockID      = int64(0x524d4d5f52415050) // "RMM_RAPP"
)

// ErrTooManyProposals is returned when the pending proposal queue is full.
var ErrTooManyProposals = errors.New("too many pending remote approval proposals awaiting review")

// SetRemoteApproval sets or clears the tri-state remote_approval_required
// override on a client, site, department (device_group), or device (agent).
// A nil value clears the override so the entity inherits from its parent.
// On a client (top of the hierarchy), an explicit false is normalized to nil
// (off/default); on site, department, and device, explicit false disables
// approval even when an ancestor requires it.
func (s *Store) SetRemoteApproval(ctx context.Context, scopeType, id string, required *bool) error {
	var q string
	switch scopeType {
	case models.ScopeClient:
		if required != nil && !*required {
			required = nil
		}
		q = `UPDATE clients SET remote_approval_required=$2 WHERE id=$1`
	case models.ScopeSite:
		q = `UPDATE sites SET remote_approval_required=$2 WHERE id=$1`
	case models.ScopeGroup:
		q = `UPDATE device_groups SET remote_approval_required=$2 WHERE id=$1`
	case models.ScopeAgent:
		q = `UPDATE agents SET remote_approval_required=$2 WHERE id=$1`
	default:
		return fmt.Errorf("invalid remote approval scope: %s", scopeType)
	}
	ct, err := s.pool.Exec(ctx, q, id, required)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetBulkAgentRemoteApproval atomically sets or clears remote_approval_required
// on every listed agent. All-or-none: if any ID does not exist, nothing changes.
func (s *Store) SetBulkAgentRemoteApproval(ctx context.Context, ids []string, required *bool) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	ct, err := tx.Exec(ctx, `UPDATE agents SET remote_approval_required=$2 WHERE id = ANY($1::uuid[])`, ids, required)
	if err != nil {
		return err
	}
	if ct.RowsAffected() != int64(len(ids)) {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

// GetScopeRemoteApproval returns the raw tri-state remote_approval_required
// setting stored on a client, site, or department.
func (s *Store) GetScopeRemoteApproval(ctx context.Context, scopeType, id string) (*bool, error) {
	var q string
	switch scopeType {
	case models.ScopeClient:
		q = `SELECT remote_approval_required FROM clients WHERE id=$1`
	case models.ScopeSite:
		q = `SELECT remote_approval_required FROM sites WHERE id=$1`
	case models.ScopeGroup:
		q = `SELECT remote_approval_required FROM device_groups WHERE id=$1`
	default:
		return nil, fmt.Errorf("invalid remote approval scope: %s", scopeType)
	}
	var val *bool
	err := s.pool.QueryRow(ctx, q, id).Scan(&val)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return val, err
}

// ResolveRemoteApproval resolves whether end-user approval is required for a
// device and which hierarchy level decided it (agent -> group -> site -> client -> default).
func (s *Store) ResolveRemoteApproval(ctx context.Context, agentID string) (effective bool, source string, err error) {
	err = s.pool.QueryRow(ctx, `SELECT
		COALESCE(a.remote_approval_required, g.remote_approval_required, s.remote_approval_required, c.remote_approval_required, FALSE),
		CASE
			WHEN a.remote_approval_required IS NOT NULL THEN 'agent'
			WHEN g.remote_approval_required IS NOT NULL THEN 'group'
			WHEN s.remote_approval_required IS NOT NULL THEN 'site'
			WHEN c.remote_approval_required IS NOT NULL THEN 'client'
			ELSE 'default'
		END
		FROM agents a
		LEFT JOIN device_groups g ON g.id = a.group_id
		LEFT JOIN sites s ON s.id = a.site_id
		LEFT JOIN clients c ON c.id = s.client_id
		WHERE a.id=$1`, agentID).Scan(&effective, &source)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "", ErrNotFound
	}
	return effective, source, err
}

// RecordRemoteConsent atomically records a one-shot end-user consent decision
// reported by the authenticated endpoint agent for a native approval-gated
// remote session. Returns (createdBy, true, nil) on the first valid decision,
// and ("", false, nil) if the session does not belong to agentID, did not
// require approval, or already recorded a decision.
func (s *Store) RecordRemoteConsent(ctx context.Context, sessionID, agentID, decision string) (createdBy string, recorded bool, err error) {
	if !models.ValidRemoteConsentDecision(decision) {
		return "", false, fmt.Errorf("invalid remote consent decision: %q", decision)
	}
	err = s.pool.QueryRow(ctx, `UPDATE remote_sessions
		SET consent_decision = $3
		WHERE id = $1
		  AND agent_id = $2
		  AND provider = 'native'
		  AND require_approval = TRUE
		  AND consent_decision = ''
		  AND created_at > now() - interval '15 minutes'
		RETURNING created_by`, sessionID, agentID, decision).Scan(&createdBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return createdBy, true, nil
}

// WouldLowerRemoteApprovalOnMove reports whether moving the given agents to
// (destSiteID, destGroupID) would transition any agent's effective remote
// approval requirement from TRUE to FALSE. Used to prevent roles holding
// clients.manage (without devices.remote.approval) from bypassing approval by
// re-filing devices out of an approval-required hierarchy.
func (s *Store) WouldLowerRemoteApprovalOnMove(ctx context.Context, agentIDs []string, destSiteID, destGroupID *string) (bool, error) {
	if len(agentIDs) == 0 {
		return false, nil
	}
	var dstSite, dstGroup *string
	if destSiteID != nil && *destSiteID != "" {
		dstSite = destSiteID
	}
	if destGroupID != nil && *destGroupID != "" {
		dstGroup = destGroupID
	}
	var lowers bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1
		FROM agents a
		LEFT JOIN device_groups cg ON cg.id = a.group_id
		LEFT JOIN sites cs ON cs.id = a.site_id
		LEFT JOIN clients cc ON cc.id = cs.client_id
		LEFT JOIN device_groups dg ON dg.id = $2::uuid
		LEFT JOIN sites ds ON ds.id = $3::uuid
		LEFT JOIN clients dc ON dc.id = ds.client_id
		WHERE a.id = ANY($1::uuid[])
		  AND COALESCE(a.remote_approval_required, cg.remote_approval_required, cs.remote_approval_required, cc.remote_approval_required, FALSE) = TRUE
		  AND COALESCE(a.remote_approval_required, dg.remote_approval_required, ds.remote_approval_required, dc.remote_approval_required, FALSE) = FALSE
	)`, agentIDs, dstGroup, dstSite).Scan(&lowers)
	return lowers, err
}

// WouldLowerRemoteApprovalOnGroupChange reports whether reassigning agentID's
// department to destGroupID (keeping its current site) lowers effective remote
// approval from TRUE to FALSE.
func (s *Store) WouldLowerRemoteApprovalOnGroupChange(ctx context.Context, agentID string, destGroupID *string) (bool, error) {
	var dstGroup *string
	if destGroupID != nil && *destGroupID != "" {
		dstGroup = destGroupID
	}
	var lowers bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1
		FROM agents a
		LEFT JOIN device_groups cg ON cg.id = a.group_id
		LEFT JOIN device_groups dg ON dg.id = $2::uuid
		LEFT JOIN sites s ON s.id = a.site_id
		LEFT JOIN clients c ON c.id = s.client_id
		WHERE a.id = $1::uuid
		  AND COALESCE(a.remote_approval_required, cg.remote_approval_required, s.remote_approval_required, c.remote_approval_required, FALSE) = TRUE
		  AND COALESCE(a.remote_approval_required, dg.remote_approval_required, s.remote_approval_required, c.remote_approval_required, FALSE) = FALSE
	)`, agentID, dstGroup).Scan(&lowers)
	return lowers, err
}

// WouldLowerRemoteApprovalOnDelete reports whether deleting an org container
// (group, site, or client) would transition any device's effective remote
// approval requirement from TRUE to FALSE.
func (s *Store) WouldLowerRemoteApprovalOnDelete(ctx context.Context, scopeType, scopeID string) (bool, error) {
	var q string
	switch scopeType {
	case models.ScopeGroup:
		q = `SELECT EXISTS (
			SELECT 1
			FROM agents a
			JOIN device_groups g ON g.id = a.group_id
			LEFT JOIN sites s ON s.id = a.site_id
			LEFT JOIN clients c ON c.id = s.client_id
			WHERE a.group_id = $1::uuid
			  AND COALESCE(a.remote_approval_required, g.remote_approval_required, s.remote_approval_required, c.remote_approval_required, FALSE) = TRUE
			  AND COALESCE(a.remote_approval_required, s.remote_approval_required, c.remote_approval_required, FALSE) = FALSE
		)`
	case models.ScopeSite:
		q = `SELECT EXISTS (
			SELECT 1
			FROM agents a
			LEFT JOIN device_groups g ON g.id = a.group_id
			JOIN sites s ON s.id = a.site_id
			LEFT JOIN clients c ON c.id = s.client_id
			WHERE a.site_id = $1::uuid
			  AND COALESCE(a.remote_approval_required, g.remote_approval_required, s.remote_approval_required, c.remote_approval_required, FALSE) = TRUE
			  AND COALESCE(a.remote_approval_required, FALSE) = FALSE
		)`
	case models.ScopeClient:
		q = `SELECT EXISTS (
			SELECT 1
			FROM agents a
			LEFT JOIN device_groups g ON g.id = a.group_id
			JOIN sites s ON s.id = a.site_id
			JOIN clients c ON c.id = s.client_id
			WHERE s.client_id = $1::uuid
			  AND COALESCE(a.remote_approval_required, g.remote_approval_required, s.remote_approval_required, c.remote_approval_required, FALSE) = TRUE
			  AND COALESCE(a.remote_approval_required, FALSE) = FALSE
		)`
	default:
		return false, fmt.Errorf("invalid remote approval delete scope: %s", scopeType)
	}
	var lowers bool
	err := s.pool.QueryRow(ctx, q, scopeID).Scan(&lowers)
	return lowers, err
}

const remoteApprovalProposalCols = `id, scope_type, target_id, agent_ids::text[], required, reason, status, proposed_by, decided_by, result, created_at, decided_at`

func scanRemoteApprovalProposal(row pgx.Row) (*models.RemoteApprovalProposal, error) {
	var p models.RemoteApprovalProposal
	var result []byte
	err := row.Scan(&p.ID, &p.ScopeType, &p.TargetID, &p.AgentIDs, &p.Required, &p.Reason, &p.Status,
		&p.ProposedBy, &p.DecidedBy, &result, &p.CreatedAt, &p.DecidedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if p.AgentIDs == nil {
		p.AgentIDs = []string{}
	}
	p.Result = json.RawMessage(result)
	return &p, nil
}

// CreateRemoteApprovalProposal stores a human-reviewed proposal without altering
// any client, site, department, or device policy. Enforces a hard cap on open
// pending proposals inside a serialized transaction.
func (s *Store) CreateRemoteApprovalProposal(ctx context.Context, p *models.RemoteApprovalProposal) (*models.RemoteApprovalProposal, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, remoteApprovalProposalLockID); err != nil {
		return nil, err
	}
	var open int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM remote_approval_proposals WHERE status='awaiting_approval'`).Scan(&open); err != nil {
		return nil, err
	}
	if open >= MaxPendingRemoteApprovalProposals {
		return nil, ErrTooManyProposals
	}
	agentIDs := p.AgentIDs
	if agentIDs == nil {
		agentIDs = []string{}
	}
	required := p.Required
	if p.ScopeType == models.ScopeClient && required != nil && !*required {
		required = nil
	}
	created, err := scanRemoteApprovalProposal(tx.QueryRow(ctx, `INSERT INTO remote_approval_proposals
		(id, scope_type, target_id, agent_ids, required, reason, proposed_by)
		VALUES ($1, $2, $3, $4::uuid[], $5, $6, $7) RETURNING `+remoteApprovalProposalCols,
		newID(), p.ScopeType, p.TargetID, agentIDs, required, p.Reason, p.ProposedBy))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return created, nil
}

// GetRemoteApprovalProposal fetches one proposal by ID.
func (s *Store) GetRemoteApprovalProposal(ctx context.Context, id string) (*models.RemoteApprovalProposal, error) {
	return scanRemoteApprovalProposal(s.pool.QueryRow(ctx, `SELECT `+remoteApprovalProposalCols+` FROM remote_approval_proposals WHERE id=$1`, id))
}

// ListRemoteApprovalProposals returns proposals, pending first then most recent.
func (s *Store) ListRemoteApprovalProposals(ctx context.Context, status string, limit int) ([]models.RemoteApprovalProposal, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var (
		rows pgx.Rows
		err  error
	)
	if status != "" {
		rows, err = s.pool.Query(ctx, `SELECT `+remoteApprovalProposalCols+` FROM remote_approval_proposals
			WHERE status=$1 ORDER BY created_at DESC LIMIT $2`, status, limit)
	} else {
		rows, err = s.pool.Query(ctx, `SELECT `+remoteApprovalProposalCols+` FROM remote_approval_proposals
			ORDER BY (status = 'awaiting_approval') DESC, created_at DESC LIMIT $1`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.RemoteApprovalProposal{}
	for rows.Next() {
		p, err := scanRemoteApprovalProposal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// ClaimRemoteApprovalProposal atomically transitions one waiting proposal to
// approved for a single caller so concurrent approvals cannot apply twice.
func (s *Store) ClaimRemoteApprovalProposal(ctx context.Context, id, decidedBy string) (*models.RemoteApprovalProposal, error) {
	p, err := scanRemoteApprovalProposal(s.pool.QueryRow(ctx, `UPDATE remote_approval_proposals
		SET status='approved', decided_by=$2, decided_at=now()
		WHERE id=$1 AND status='awaiting_approval' RETURNING `+remoteApprovalProposalCols, id, decidedBy))
	if errors.Is(err, ErrNotFound) {
		if _, getErr := s.GetRemoteApprovalProposal(ctx, id); getErr == nil {
			return nil, ErrConflict
		}
	}
	return p, err
}

// FinishRemoteApprovalProposal records the final outcome of a claimed proposal.
func (s *Store) FinishRemoteApprovalProposal(ctx context.Context, id, status string, result any) error {
	if status != "completed" && status != "failed" {
		return fmt.Errorf("invalid final status %q", status)
	}
	body, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE remote_approval_proposals SET status=$2, result=$3 WHERE id=$1 AND status='approved'`, id, status, body)
	return err
}

// RejectRemoteApprovalProposal discards a waiting proposal without applying it.
func (s *Store) RejectRemoteApprovalProposal(ctx context.Context, id, decidedBy string) error {
	ct, err := s.pool.Exec(ctx, `UPDATE remote_approval_proposals
		SET status='rejected', decided_by=$2, decided_at=$3
		WHERE id=$1 AND status='awaiting_approval'`, id, decidedBy, time.Now())
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		if _, getErr := s.GetRemoteApprovalProposal(ctx, id); getErr != nil {
			return getErr
		}
		return ErrConflict
	}
	return nil
}
