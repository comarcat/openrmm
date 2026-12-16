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
