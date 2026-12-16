package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/p1ngu/rmm/internal/models"
)

// SetRemoteApproval sets or clears the tri-state remote_approval_required
// override on a client, site, department (device_group), or device (agent).
// A nil value clears the override so the entity inherits from its parent.
func (s *Store) SetRemoteApproval(ctx context.Context, scopeType, id string, required *bool) error {
	var q string
	switch scopeType {
	case models.ScopeClient:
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
		RETURNING created_by`, sessionID, agentID, decision).Scan(&createdBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return createdBy, true, nil
}
