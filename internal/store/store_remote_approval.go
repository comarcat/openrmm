package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/p1ngu/rmm/internal/models"
)

const (
	// MaxPendingRemoteApprovalProposalsPerActor bounds how many open proposals
	// one proposer may have awaiting review at once, preventing one noisy
	// actor from starving other operators' queues.
	MaxPendingRemoteApprovalProposalsPerActor = 20
	// MaxPendingRemoteApprovalProposals bounds the total open AI/MCP proposal
	// queue across all proposers.
	MaxPendingRemoteApprovalProposals = 500
	remoteApprovalProposalLockID      = int64(0x524d4d5f52415050) // "RMM_RAPP"
	remoteApprovalHierarchyLockID     = int64(0x524d4d5f52414849) // "RMM_RAHI"
)

// ErrTooManyProposals is returned when the pending proposal queue is full.
var ErrTooManyProposals = errors.New("too many pending remote approval proposals awaiting review")

// ErrAncestorApprovalRequired is returned when a restricted user tries to
// explicitly disable remote access approval required by an ancestor scope
// outside their access scope (or move a device out from under such an ancestor).
var ErrAncestorApprovalRequired = errors.New("cannot disable remote access approval required by an ancestor outside your scope")

// ErrApprovalPermissionRequired is returned when a caller without
// devices.remote.approval attempts an org move or delete that would drop any
// device from requiring remote access approval to not requiring it.
var ErrApprovalPermissionRequired = errors.New("disabling required remote access approval requires " + models.PermDevicesRemoteApproval)

// lockApprovalHierarchyTx serializes remote-approval policy writes, org
// container deletions, and device hierarchy moves within a transaction so
// ancestor-approval checks and mutations cannot race under READ COMMITTED.
func lockApprovalHierarchyTx(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, remoteApprovalHierarchyLockID)
	return err
}

// AgentApprovalChange records one device's previous remote_approval_required
// setting before an atomic update so the API can emit per-device audit records.
type AgentApprovalChange struct {
	ID       string
	Hostname string
	Previous *bool
}

// RemoteApprovalApplyResult returns the completed proposal and before/after
// state from an atomic ApplyRemoteApprovalProposal transaction.
type RemoteApprovalApplyResult struct {
	Proposal     *models.RemoteApprovalProposal
	TargetName   string
	Previous     *bool
	AppliedValue *bool
	AgentChanges []AgentApprovalChange
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// scopeAllowedForUserTx matches Store.ScopeAllowedForUser inside an existing
// transaction so approval and mutation re-check complete tenant control
// atomically against locked rows.
func scopeAllowedForUserTx(ctx context.Context, q rowQuerier, userID, scopeType, scopeID string) (bool, error) {
	if userID == "" {
		return true, nil
	}
	var ok bool
	err := q.QueryRow(ctx, `SELECT CASE $2
		WHEN 'client' THEN EXISTS (SELECT 1 FROM clients c WHERE c.id=$3) AND (
		  NOT EXISTS (SELECT 1 FROM user_scopes WHERE user_id=$1)
		  OR EXISTS (SELECT 1 FROM user_scopes WHERE user_id=$1 AND scope_type='client' AND scope_id=$3))
		WHEN 'site' THEN EXISTS (SELECT 1 FROM sites si WHERE si.id=$3) AND (
		  NOT EXISTS (SELECT 1 FROM user_scopes WHERE user_id=$1)
		  OR EXISTS (SELECT 1 FROM user_scopes us WHERE us.user_id=$1 AND (
		    (us.scope_type='site' AND us.scope_id=$3)
		    OR (us.scope_type='client' AND us.scope_id=(SELECT client_id FROM sites WHERE id=$3)))))
		WHEN 'group' THEN EXISTS (SELECT 1 FROM device_groups g WHERE g.id=$3) AND (
		  NOT EXISTS (SELECT 1 FROM user_scopes WHERE user_id=$1)
		  OR EXISTS (SELECT 1 FROM user_scopes us WHERE us.user_id=$1 AND (
		    (us.scope_type='group' AND us.scope_id=$3)
		    OR (us.scope_type='site' AND us.scope_id=(SELECT site_id FROM device_groups WHERE id=$3))
		    OR (us.scope_type='client' AND us.scope_id=(SELECT si.client_id FROM device_groups g JOIN sites si ON si.id=g.site_id WHERE g.id=$3)))))
		WHEN 'agent' THEN EXISTS (SELECT 1 FROM agents a WHERE a.id=$3) AND (
		  NOT EXISTS (SELECT 1 FROM user_scopes WHERE user_id=$1)
		  OR EXISTS (SELECT 1 FROM user_scopes us WHERE us.user_id=$1 AND (
		    (us.scope_type='agent' AND us.scope_id=$3)
		    OR (us.scope_type='group' AND us.scope_id=(SELECT group_id FROM agents WHERE id=$3))
		    OR (us.scope_type='site' AND us.scope_id=(SELECT site_id FROM agents WHERE id=$3))
		    OR (us.scope_type='client' AND us.scope_id=(SELECT si.client_id FROM agents a JOIN sites si ON si.id=a.site_id WHERE a.id=$3)))))
		ELSE FALSE END`, userID, scopeType, scopeID).Scan(&ok)
	return ok, err
}

// wouldWeakenAncestorApprovalTx reports whether a restricted user setting
// required=false on a lower scope would disable an approval requirement set by
// an ancestor outside that user's access scope. Unrestricted principals are
// always allowed to set lower-level false overrides.
//
// It walks up from the target and stops only at a FALSE, which already exempts
// what is below it. A TRUE the user controls does not end the walk: they could
// set it themselves, so it must not hide the requirement of an ancestor above.
// A target that is already FALSE loses nothing, so setting it again is allowed.
func wouldWeakenAncestorApprovalTx(ctx context.Context, q rowQuerier, scopeUserID, scopeType, targetID string, agentIDs []string, required *bool) (bool, error) {
	if scopeUserID == "" || required == nil || *required {
		return false, nil
	}
	var weakens bool
	switch scopeType {
	case models.ScopeClient:
		return false, nil
	case models.ScopeSite:
		err := q.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1
			FROM sites s
			JOIN clients c ON c.id = s.client_id
			WHERE s.id = $2::uuid
			  AND s.remote_approval_required IS DISTINCT FROM FALSE
			  AND EXISTS (SELECT 1 FROM user_scopes WHERE user_id = $1::uuid)
			  AND c.remote_approval_required = TRUE
			  AND NOT EXISTS (
			      SELECT 1 FROM user_scopes us
			      WHERE us.user_id = $1::uuid AND us.scope_type = 'client' AND us.scope_id = c.id
			  )
		)`, scopeUserID, targetID).Scan(&weakens)
		return weakens, err
	case models.ScopeGroup:
		err := q.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1
			FROM device_groups g
			LEFT JOIN sites s ON s.id = g.site_id
			LEFT JOIN clients c ON c.id = s.client_id
			WHERE g.id = $2::uuid
			  AND g.remote_approval_required IS DISTINCT FROM FALSE
			  AND EXISTS (SELECT 1 FROM user_scopes WHERE user_id = $1::uuid)
			  AND (
			      (s.remote_approval_required = TRUE AND NOT EXISTS (
			          SELECT 1 FROM user_scopes us
			          WHERE us.user_id = $1::uuid AND (
			              (us.scope_type = 'site' AND us.scope_id = s.id)
			              OR (us.scope_type = 'client' AND us.scope_id = c.id)
			          )
			      ))
			      OR (s.remote_approval_required IS DISTINCT FROM FALSE AND c.remote_approval_required = TRUE AND NOT EXISTS (
			          SELECT 1 FROM user_scopes us
			          WHERE us.user_id = $1::uuid AND us.scope_type = 'client' AND us.scope_id = c.id
			      ))
			  )
		)`, scopeUserID, targetID).Scan(&weakens)
		return weakens, err
	case models.ScopeAgent:
		ids := agentIDs
		if len(ids) == 0 && targetID != "" {
			ids = []string{targetID}
		}
		if len(ids) == 0 {
			return false, nil
		}
		err := q.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1
			FROM agents a
			LEFT JOIN device_groups g ON g.id = a.group_id
			LEFT JOIN sites s ON s.id = a.site_id
			LEFT JOIN clients c ON c.id = s.client_id
			WHERE a.id = ANY($2::uuid[])
			  AND a.remote_approval_required IS DISTINCT FROM FALSE
			  AND EXISTS (SELECT 1 FROM user_scopes WHERE user_id = $1::uuid)
			  AND (
			      (g.remote_approval_required = TRUE AND NOT EXISTS (
			          SELECT 1 FROM user_scopes us
			          WHERE us.user_id = $1::uuid AND (
			              (us.scope_type = 'group' AND us.scope_id = g.id)
			              OR (us.scope_type = 'site' AND us.scope_id = s.id)
			              OR (us.scope_type = 'client' AND us.scope_id = c.id)
			          )
			      ))
			      OR (g.remote_approval_required IS DISTINCT FROM FALSE AND s.remote_approval_required = TRUE AND NOT EXISTS (
			          SELECT 1 FROM user_scopes us
			          WHERE us.user_id = $1::uuid AND (
			              (us.scope_type = 'site' AND us.scope_id = s.id)
			              OR (us.scope_type = 'client' AND us.scope_id = c.id)
			          )
			      ))
			      OR (g.remote_approval_required IS DISTINCT FROM FALSE AND s.remote_approval_required IS DISTINCT FROM FALSE AND c.remote_approval_required = TRUE AND NOT EXISTS (
			          SELECT 1 FROM user_scopes us
			          WHERE us.user_id = $1::uuid AND us.scope_type = 'client' AND us.scope_id = c.id
			      ))
			  )
		)`, scopeUserID, ids).Scan(&weakens)
		return weakens, err
	default:
		return false, fmt.Errorf("invalid remote approval scope: %s", scopeType)
	}
}

// WouldWeakenAncestorApproval reports whether a restricted user setting
// required=false would disable remote approval required by an ancestor outside
// their scope.
func (s *Store) WouldWeakenAncestorApproval(ctx context.Context, scopeUserID, scopeType, targetID string, agentIDs []string, required *bool) (bool, error) {
	return wouldWeakenAncestorApprovalTx(ctx, s.pool, scopeUserID, scopeType, targetID, agentIDs, required)
}

func lockScopeRemoteApprovalTx(ctx context.Context, tx pgx.Tx, scopeType, id string) (name string, prev *bool, err error) {
	var q string
	switch scopeType {
	case models.ScopeClient:
		q = `SELECT name, remote_approval_required FROM clients WHERE id=$1 FOR UPDATE`
	case models.ScopeSite:
		q = `SELECT name, remote_approval_required FROM sites WHERE id=$1 FOR UPDATE`
	case models.ScopeGroup:
		q = `SELECT name, remote_approval_required FROM device_groups WHERE id=$1 FOR UPDATE`
	case models.ScopeAgent:
		q = `SELECT hostname, remote_approval_required FROM agents WHERE id=$1 FOR UPDATE`
	default:
		return "", nil, fmt.Errorf("invalid remote approval scope: %s", scopeType)
	}
	if err := tx.QueryRow(ctx, q, id).Scan(&name, &prev); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil, ErrNotFound
		}
		return "", nil, err
	}
	return name, prev, nil
}

func updateScopeRemoteApprovalTx(ctx context.Context, tx pgx.Tx, scopeType, id string, required *bool) (*bool, error) {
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
		return nil, fmt.Errorf("invalid remote approval scope: %s", scopeType)
	}
	ct, err := tx.Exec(ctx, q, id, required)
	if err != nil {
		return nil, err
	}
	if ct.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return required, nil
}

// SetScopeRemoteApproval atomically locks the target entity, re-verifies
// complete tenant scope and ancestor protection inside a transaction, applies
// the tri-state remote_approval_required policy, and returns the target name
// and previous value for auditing.
func (s *Store) SetScopeRemoteApproval(ctx context.Context, scopeType, id, scopeUserID string, required *bool) (name string, previous *bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockApprovalHierarchyTx(ctx, tx); err != nil {
		return "", nil, err
	}
	name, previous, err = lockScopeRemoteApprovalTx(ctx, tx, scopeType, id)
	if err != nil {
		return "", nil, err
	}
	if scopeUserID != "" {
		ok, err := scopeAllowedForUserTx(ctx, tx, scopeUserID, scopeType, id)
		if err != nil {
			return "", nil, err
		}
		if !ok {
			return "", nil, ErrNotFound
		}
		weakens, err := wouldWeakenAncestorApprovalTx(ctx, tx, scopeUserID, scopeType, id, nil, required)
		if err != nil {
			return "", nil, err
		}
		if weakens {
			return "", nil, ErrAncestorApprovalRequired
		}
	}
	if _, err := updateScopeRemoteApprovalTx(ctx, tx, scopeType, id, required); err != nil {
		return "", nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", nil, err
	}
	return name, previous, nil
}

// SetRemoteApproval sets or clears the tri-state remote_approval_required
// override on a client, site, department (device_group), or device (agent)
// without a user scope restriction.
func (s *Store) SetRemoteApproval(ctx context.Context, scopeType, id string, required *bool) error {
	_, _, err := s.SetScopeRemoteApproval(ctx, scopeType, id, "", required)
	return err
}

func lockScopedAgentsForApprovalTx(ctx context.Context, tx pgx.Tx, ids []string, scopeUserID string) ([]AgentApprovalChange, error) {
	rows, err := tx.Query(ctx, `SELECT a.id, a.hostname, a.remote_approval_required
		FROM agents a
		WHERE a.id = ANY($2::uuid[]) AND `+agentVisible+`
		ORDER BY a.id
		FOR UPDATE`, scopeArg(scopeUserID), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	changes := make([]AgentApprovalChange, 0, len(ids))
	for rows.Next() {
		var ch AgentApprovalChange
		if err := rows.Scan(&ch.ID, &ch.Hostname, &ch.Previous); err != nil {
			return nil, err
		}
		changes = append(changes, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(changes) != len(ids) {
		return nil, ErrNotFound
	}
	return changes, nil
}

// SetBulkAgentRemoteApproval atomically locks every listed agent, verifies
// existence, tenant scope, and ancestor protection, updates
// remote_approval_required all-or-none, and returns each device's hostname and
// previous setting for per-device auditing.
func (s *Store) SetBulkAgentRemoteApproval(ctx context.Context, ids []string, scopeUserID string, required *bool) ([]AgentApprovalChange, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockApprovalHierarchyTx(ctx, tx); err != nil {
		return nil, err
	}
	changes, err := lockScopedAgentsForApprovalTx(ctx, tx, ids, scopeUserID)
	if err != nil {
		return nil, err
	}
	if scopeUserID != "" {
		weakens, err := wouldWeakenAncestorApprovalTx(ctx, tx, scopeUserID, models.ScopeAgent, "", ids, required)
		if err != nil {
			return nil, err
		}
		if weakens {
			return nil, ErrAncestorApprovalRequired
		}
	}
	ct, err := tx.Exec(ctx, `UPDATE agents SET remote_approval_required=$2 WHERE id = ANY($1::uuid[])`, ids, required)
	if err != nil {
		return nil, err
	}
	if ct.RowsAffected() != int64(len(ids)) {
		return nil, ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return changes, nil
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

// ScopeRemoteApprovalImpact returns the container's display name, raw tri-state
// setting, whether an ancestor above this container requires approval, total
// device count under it, and how many of those devices are exempt by a
// lower-level explicit FALSE (which enabling or inheriting TRUE would not
// override).
func (s *Store) ScopeRemoteApprovalImpact(ctx context.Context, scopeType, scopeID string) (name string, current *bool, ancestorRequired bool, affected int, lowerOff int, err error) {
	var q string
	switch scopeType {
	case models.ScopeClient:
		q = `SELECT c.name, c.remote_approval_required, FALSE,
			COUNT(a.id),
			COUNT(a.id) FILTER (WHERE COALESCE(a.remote_approval_required, g.remote_approval_required, s.remote_approval_required) = FALSE)
			FROM clients c
			LEFT JOIN sites s ON s.client_id = c.id
			LEFT JOIN agents a ON a.site_id = s.id
			LEFT JOIN device_groups g ON g.id = a.group_id
			WHERE c.id = $1
			GROUP BY c.id, c.name, c.remote_approval_required`
	case models.ScopeSite:
		q = `SELECT s.name, s.remote_approval_required, COALESCE(c.remote_approval_required, FALSE),
			COUNT(a.id),
			COUNT(a.id) FILTER (WHERE COALESCE(a.remote_approval_required, g.remote_approval_required) = FALSE)
			FROM sites s
			LEFT JOIN clients c ON c.id = s.client_id
			LEFT JOIN agents a ON a.site_id = s.id
			LEFT JOIN device_groups g ON g.id = a.group_id
			WHERE s.id = $1
			GROUP BY s.id, s.name, s.remote_approval_required, c.remote_approval_required`
	case models.ScopeGroup:
		q = `SELECT g.name, g.remote_approval_required, COALESCE(s.remote_approval_required, c.remote_approval_required, FALSE),
			COUNT(a.id),
			COUNT(a.id) FILTER (WHERE a.remote_approval_required = FALSE)
			FROM device_groups g
			LEFT JOIN sites s ON s.id = g.site_id
			LEFT JOIN clients c ON c.id = s.client_id
			LEFT JOIN agents a ON a.group_id = g.id
			WHERE g.id = $1
			GROUP BY g.id, g.name, g.remote_approval_required, s.remote_approval_required, c.remote_approval_required`
	default:
		return "", nil, false, 0, 0, fmt.Errorf("invalid remote approval scope: %s", scopeType)
	}
	err = s.pool.QueryRow(ctx, q, scopeID).Scan(&name, &current, &ancestorRequired, &affected, &lowerOff)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, false, 0, 0, ErrNotFound
	}
	return name, current, ancestorRequired, affected, lowerOff, err
}

// ProposalAgentDetails batch-loads hostname, site name, and current effective
// remote approval state for a set of device IDs shown in proposal review UIs.
func (s *Store) ProposalAgentDetails(ctx context.Context, agentIDs []string) (map[string]models.RemoteApprovalProposalAgent, error) {
	out := make(map[string]models.RemoteApprovalProposalAgent, len(agentIDs))
	if len(agentIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT a.id, a.hostname, COALESCE(s.name, ''),
		COALESCE(a.remote_approval_required, g.remote_approval_required, s.remote_approval_required, c.remote_approval_required, FALSE)
		FROM agents a
		LEFT JOIN device_groups g ON g.id = a.group_id
		LEFT JOIN sites s ON s.id = a.site_id
		LEFT JOIN clients c ON c.id = s.client_id
		WHERE a.id = ANY($1::uuid[])`, agentIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d models.RemoteApprovalProposalAgent
		if err := rows.Scan(&d.ID, &d.Hostname, &d.SiteName, &d.EffectiveRemoteApproval); err != nil {
			return nil, err
		}
		out[d.ID] = d
	}
	return out, rows.Err()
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

type rowsQuerier interface {
	rowQuerier
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// wouldEscapeAncestorApprovalOnMoveTx reports whether a restricted user moving
// any of agentIDs to (destSiteID, destGroupID) would move a device out from
// under an outside-scope ancestor's approval requirement to a destination that
// is not also governed by an outside-scope ancestor approval requirement.
//
// Crucially, this ignores a.remote_approval_required = TRUE and ignores any
// in-scope TRUE at the destination (since the restricted caller could set them
// before the move and clear them right after to defeat ancestor approval).
func wouldEscapeAncestorApprovalOnMoveTx(ctx context.Context, q rowQuerier, scopeUserID string, agentIDs []string, destSiteID, destGroupID *string) (bool, error) {
	if scopeUserID == "" || len(agentIDs) == 0 {
		return false, nil
	}
	var dstSite, dstGroup *string
	if destSiteID != nil && *destSiteID != "" {
		dstSite = destSiteID
	}
	if destGroupID != nil && *destGroupID != "" {
		dstGroup = destGroupID
	}
	var escapes bool
	err := q.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1
		FROM agents a
		LEFT JOIN device_groups cg ON cg.id = a.group_id
		LEFT JOIN sites cs ON cs.id = a.site_id
		LEFT JOIN clients cc ON cc.id = cs.client_id
		LEFT JOIN sites ds ON ds.id = $4::uuid
		LEFT JOIN clients dc ON dc.id = ds.client_id
		LEFT JOIN device_groups dg ON dg.id = CASE
			WHEN $3::uuid IS NOT NULL THEN $3::uuid
			WHEN EXISTS (SELECT 1 FROM device_groups kg WHERE kg.id = a.group_id AND kg.site_id = $4::uuid) THEN a.group_id
			ELSE NULL
		END
		WHERE a.id = ANY($2::uuid[])
		  AND a.remote_approval_required IS DISTINCT FROM FALSE
		  AND EXISTS (SELECT 1 FROM user_scopes WHERE user_id = $1::uuid)
		  AND (
		      (cg.remote_approval_required = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND (
		              (us.scope_type = 'group' AND us.scope_id = cg.id)
		              OR (us.scope_type = 'site' AND us.scope_id = cs.id)
		              OR (us.scope_type = 'client' AND us.scope_id = cc.id)
		          )
		      ))
		      OR (cg.remote_approval_required IS DISTINCT FROM FALSE AND cs.remote_approval_required = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND (
		              (us.scope_type = 'site' AND us.scope_id = cs.id)
		              OR (us.scope_type = 'client' AND us.scope_id = cc.id)
		          )
		      ))
		      OR (cg.remote_approval_required IS DISTINCT FROM FALSE AND cs.remote_approval_required IS DISTINCT FROM FALSE AND cc.remote_approval_required = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND us.scope_type = 'client' AND us.scope_id = cc.id
		      ))
		  )
		  AND NOT (
		      (COALESCE(dg.remote_approval_required, FALSE) = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND (
		              (us.scope_type = 'group' AND us.scope_id = dg.id)
		              OR (us.scope_type = 'site' AND us.scope_id = ds.id)
		              OR (us.scope_type = 'client' AND us.scope_id = dc.id)
		          )
		      ))
		      OR (dg.remote_approval_required IS DISTINCT FROM FALSE AND COALESCE(ds.remote_approval_required, FALSE) = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND (
		              (us.scope_type = 'site' AND us.scope_id = ds.id)
		              OR (us.scope_type = 'client' AND us.scope_id = dc.id)
		          )
		      ))
		      OR (dg.remote_approval_required IS DISTINCT FROM FALSE AND ds.remote_approval_required IS DISTINCT FROM FALSE AND COALESCE(dc.remote_approval_required, FALSE) = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND us.scope_type = 'client' AND us.scope_id = dc.id
		      ))
		  )
	)`, scopeUserID, agentIDs, dstGroup, dstSite).Scan(&escapes)
	return escapes, err
}

// wouldEscapeAncestorApprovalOnGroupChangeTx checks the same invariant when
// reassigning one device's department while keeping its current site.
func wouldEscapeAncestorApprovalOnGroupChangeTx(ctx context.Context, q rowQuerier, scopeUserID, agentID string, destGroupID *string) (bool, error) {
	if scopeUserID == "" {
		return false, nil
	}
	var dstGroup *string
	if destGroupID != nil && *destGroupID != "" {
		dstGroup = destGroupID
	}
	var escapes bool
	err := q.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1
		FROM agents a
		LEFT JOIN device_groups cg ON cg.id = a.group_id
		LEFT JOIN device_groups dg ON dg.id = $3::uuid
		LEFT JOIN sites s ON s.id = a.site_id
		LEFT JOIN clients c ON c.id = s.client_id
		WHERE a.id = $2::uuid
		  AND a.remote_approval_required IS DISTINCT FROM FALSE
		  AND EXISTS (SELECT 1 FROM user_scopes WHERE user_id = $1::uuid)
		  AND (
		      (cg.remote_approval_required = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND (
		              (us.scope_type = 'group' AND us.scope_id = cg.id)
		              OR (us.scope_type = 'site' AND us.scope_id = s.id)
		              OR (us.scope_type = 'client' AND us.scope_id = c.id)
		          )
		      ))
		      OR (cg.remote_approval_required IS DISTINCT FROM FALSE AND s.remote_approval_required = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND (
		              (us.scope_type = 'site' AND us.scope_id = s.id)
		              OR (us.scope_type = 'client' AND us.scope_id = c.id)
		          )
		      ))
		      OR (cg.remote_approval_required IS DISTINCT FROM FALSE AND s.remote_approval_required IS DISTINCT FROM FALSE AND c.remote_approval_required = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND us.scope_type = 'client' AND us.scope_id = c.id
		      ))
		  )
		  AND NOT (
		      (COALESCE(dg.remote_approval_required, FALSE) = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND (
		              (us.scope_type = 'group' AND us.scope_id = dg.id)
		              OR (us.scope_type = 'site' AND us.scope_id = s.id)
		              OR (us.scope_type = 'client' AND us.scope_id = c.id)
		          )
		      ))
		      OR (dg.remote_approval_required IS DISTINCT FROM FALSE AND COALESCE(s.remote_approval_required, FALSE) = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND (
		              (us.scope_type = 'site' AND us.scope_id = s.id)
		              OR (us.scope_type = 'client' AND us.scope_id = c.id)
		          )
		      ))
		      OR (dg.remote_approval_required IS DISTINCT FROM FALSE AND s.remote_approval_required IS DISTINCT FROM FALSE AND COALESCE(c.remote_approval_required, FALSE) = TRUE AND NOT EXISTS (
		          SELECT 1 FROM user_scopes us WHERE us.user_id = $1::uuid AND us.scope_type = 'client' AND us.scope_id = c.id
		      ))
		  )
	)`, scopeUserID, agentID, dstGroup).Scan(&escapes)
	return escapes, err
}

// WouldEscapeAncestorApprovalOnMove reports whether a restricted user moving
// agentIDs to (destSiteID, destGroupID) would escape an outside-scope ancestor
// approval requirement.
func (s *Store) WouldEscapeAncestorApprovalOnMove(ctx context.Context, scopeUserID string, agentIDs []string, destSiteID, destGroupID *string) (bool, error) {
	return wouldEscapeAncestorApprovalOnMoveTx(ctx, s.pool, scopeUserID, agentIDs, destSiteID, destGroupID)
}

func agentsLosingRemoteApprovalOnMoveTx(ctx context.Context, q rowsQuerier, agentIDs []string, destSiteID, destGroupID *string) ([]string, error) {
	if len(agentIDs) == 0 {
		return nil, nil
	}
	var dstSite, dstGroup *string
	if destSiteID != nil && *destSiteID != "" {
		dstSite = destSiteID
	}
	if destGroupID != nil && *destGroupID != "" {
		dstGroup = destGroupID
	}
	rows, err := q.Query(ctx, `SELECT a.id::text
		FROM agents a
		LEFT JOIN device_groups cg ON cg.id = a.group_id
		LEFT JOIN sites cs ON cs.id = a.site_id
		LEFT JOIN clients cc ON cc.id = cs.client_id
		LEFT JOIN device_groups dg ON dg.id = $2::uuid
		LEFT JOIN device_groups kg ON kg.id = a.group_id AND kg.site_id = $3::uuid
		LEFT JOIN sites ds ON ds.id = $3::uuid
		LEFT JOIN clients dc ON dc.id = ds.client_id
		WHERE a.id = ANY($1::uuid[])
		  AND COALESCE(a.remote_approval_required, cg.remote_approval_required, cs.remote_approval_required, cc.remote_approval_required, FALSE) = TRUE
		  AND COALESCE(
		      a.remote_approval_required,
		      CASE WHEN $2::uuid IS NOT NULL THEN dg.remote_approval_required ELSE kg.remote_approval_required END,
		      ds.remote_approval_required,
		      dc.remote_approval_required,
		      FALSE
		  ) = FALSE`, agentIDs, dstGroup, dstSite)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// AgentsLosingRemoteApprovalOnMove returns which of the given agents would go
// from requiring approval to not requiring it when moved to (destSiteID,
// destGroupID). Used to prevent roles holding clients.manage from bypassing
// approval by re-filing devices out of an approval-required hierarchy.
//
// When destGroupID is nil, MoveAgents preserves an agent's current department
// only if that department already belongs to destSiteID; the kg join models
// that exact rule so same-site moves without a group do not false-positive.
func (s *Store) AgentsLosingRemoteApprovalOnMove(ctx context.Context, agentIDs []string, destSiteID, destGroupID *string) ([]string, error) {
	return agentsLosingRemoteApprovalOnMoveTx(ctx, s.pool, agentIDs, destSiteID, destGroupID)
}

func wouldLowerRemoteApprovalOnGroupChangeTx(ctx context.Context, q rowQuerier, agentID string, destGroupID *string) (bool, error) {
	var dstGroup *string
	if destGroupID != nil && *destGroupID != "" {
		dstGroup = destGroupID
	}
	var lowers bool
	err := q.QueryRow(ctx, `SELECT EXISTS (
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

// WouldLowerRemoteApprovalOnGroupChange reports whether reassigning agentID's
// department to destGroupID (keeping its current site) lowers effective remote
// approval from TRUE to FALSE.
func (s *Store) WouldLowerRemoteApprovalOnGroupChange(ctx context.Context, agentID string, destGroupID *string) (bool, error) {
	return wouldLowerRemoteApprovalOnGroupChangeTx(ctx, s.pool, agentID, destGroupID)
}

func wouldLowerRemoteApprovalOnDeleteTx(ctx context.Context, q rowQuerier, scopeType, scopeID string) (bool, error) {
	var qSQL string
	switch scopeType {
	case models.ScopeGroup:
		qSQL = `SELECT EXISTS (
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
		qSQL = `SELECT EXISTS (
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
		qSQL = `SELECT EXISTS (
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
	err := q.QueryRow(ctx, qSQL, scopeID).Scan(&lowers)
	return lowers, err
}

// WouldLowerRemoteApprovalOnDelete reports whether deleting an org container
// (group, site, or client) would transition any device's effective remote
// approval requirement from TRUE to FALSE.
func (s *Store) WouldLowerRemoteApprovalOnDelete(ctx context.Context, scopeType, scopeID string) (bool, error) {
	return wouldLowerRemoteApprovalOnDeleteTx(ctx, s.pool, scopeType, scopeID)
}

// SetAgentSiteChecked atomically verifies approval-lowering and outside-scope
// ancestor protection before reassigning an agent's site.
func (s *Store) SetAgentSiteChecked(ctx context.Context, id string, siteID *string, scopeUserID string, hasApprovalPerm bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockApprovalHierarchyTx(ctx, tx); err != nil {
		return err
	}
	var exists string
	if err := tx.QueryRow(ctx, `SELECT id FROM agents WHERE id=$1 FOR UPDATE`, id).Scan(&exists); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if scopeUserID != "" {
		ok, err := scopeAllowedForUserTx(ctx, tx, scopeUserID, models.ScopeAgent, id)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if siteID != nil && *siteID != "" {
			ok, err := scopeAllowedForUserTx(ctx, tx, scopeUserID, models.ScopeSite, *siteID)
			if err != nil {
				return err
			}
			if !ok {
				return ErrNotFound
			}
		}
		escapes, err := wouldEscapeAncestorApprovalOnMoveTx(ctx, tx, scopeUserID, []string{id}, siteID, nil)
		if err != nil {
			return err
		}
		if escapes {
			return ErrAncestorApprovalRequired
		}
	}
	if !hasApprovalPerm {
		lowered, err := agentsLosingRemoteApprovalOnMoveTx(ctx, tx, []string{id}, siteID, nil)
		if err != nil {
			return err
		}
		if len(lowered) > 0 {
			return ErrApprovalPermissionRequired
		}
	}
	ct, err := tx.Exec(ctx, `UPDATE agents AS a SET site_id=$2,
		group_id=CASE
		  WHEN $2::uuid IS NULL THEN NULL
		  WHEN EXISTS (SELECT 1 FROM device_groups g WHERE g.id=a.group_id AND g.site_id=$2) THEN a.group_id
		  ELSE NULL
		END
		WHERE a.id=$1`, id, siteID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

// SetAgentGroupChecked atomically verifies approval-lowering and outside-scope
// ancestor protection before reassigning an agent's department.
func (s *Store) SetAgentGroupChecked(ctx context.Context, agentID string, groupID *string, scopeUserID string, hasApprovalPerm bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockApprovalHierarchyTx(ctx, tx); err != nil {
		return err
	}
	var exists string
	if err := tx.QueryRow(ctx, `SELECT id FROM agents WHERE id=$1 FOR UPDATE`, agentID).Scan(&exists); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if scopeUserID != "" {
		ok, err := scopeAllowedForUserTx(ctx, tx, scopeUserID, models.ScopeAgent, agentID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if groupID != nil && *groupID != "" {
			ok, err := scopeAllowedForUserTx(ctx, tx, scopeUserID, models.ScopeGroup, *groupID)
			if err != nil {
				return err
			}
			if !ok {
				return ErrNotFound
			}
		}
		escapes, err := wouldEscapeAncestorApprovalOnGroupChangeTx(ctx, tx, scopeUserID, agentID, groupID)
		if err != nil {
			return err
		}
		if escapes {
			return ErrAncestorApprovalRequired
		}
	}
	if !hasApprovalPerm {
		lowers, err := wouldLowerRemoteApprovalOnGroupChangeTx(ctx, tx, agentID, groupID)
		if err != nil {
			return err
		}
		if lowers {
			return ErrApprovalPermissionRequired
		}
	}
	if groupID == nil || *groupID == "" {
		ct, err := tx.Exec(ctx, `UPDATE agents SET group_id=NULL WHERE id=$1`, agentID)
		if err != nil {
			return err
		}
		if ct.RowsAffected() == 0 {
			return ErrNotFound
		}
		return tx.Commit(ctx)
	}
	ct, err := tx.Exec(ctx, `UPDATE agents AS a SET group_id=g.id
		FROM device_groups g
		WHERE a.id=$1 AND g.id=$2 AND a.site_id=g.site_id`, agentID, *groupID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrConflict
	}
	return tx.Commit(ctx)
}

// MoveAgentsChecked atomically verifies approval-lowering and outside-scope
// ancestor protection before moving all listed agents into (siteID, groupID).
func (s *Store) MoveAgentsChecked(ctx context.Context, ids []string, siteID string, groupID *string, scopeUserID string, hasApprovalPerm bool) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockApprovalHierarchyTx(ctx, tx); err != nil {
		return err
	}
	if _, err := lockScopedAgentsForApprovalTx(ctx, tx, ids, scopeUserID); err != nil {
		return err
	}
	if groupID != nil && *groupID != "" {
		var groupSite *string
		err := tx.QueryRow(ctx, `SELECT site_id FROM device_groups WHERE id=$1`, *groupID).Scan(&groupSite)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if groupSite == nil || *groupSite != siteID {
			return fmt.Errorf("%w: the department belongs to another site", ErrConflict)
		}
	} else {
		groupID = nil
	}
	if scopeUserID != "" {
		ok, err := scopeAllowedForUserTx(ctx, tx, scopeUserID, models.ScopeSite, siteID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if groupID != nil {
			ok, err := scopeAllowedForUserTx(ctx, tx, scopeUserID, models.ScopeGroup, *groupID)
			if err != nil {
				return err
			}
			if !ok {
				return ErrNotFound
			}
		}
		escapes, err := wouldEscapeAncestorApprovalOnMoveTx(ctx, tx, scopeUserID, ids, &siteID, groupID)
		if err != nil {
			return err
		}
		if escapes {
			return ErrAncestorApprovalRequired
		}
	}
	if !hasApprovalPerm {
		lowered, err := agentsLosingRemoteApprovalOnMoveTx(ctx, tx, ids, &siteID, groupID)
		if err != nil {
			return err
		}
		if len(lowered) > 0 {
			return ErrApprovalPermissionRequired
		}
	}
	ct, err := tx.Exec(ctx, `UPDATE agents AS a SET site_id=$2,
		group_id = CASE
		  WHEN $3::uuid IS NOT NULL THEN $3::uuid
		  WHEN EXISTS (SELECT 1 FROM device_groups g WHERE g.id=a.group_id AND g.site_id=$2) THEN a.group_id
		  ELSE NULL
		END
		WHERE a.id = ANY($1::uuid[])`, ids, siteID, groupID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() != int64(len(ids)) {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

// DeleteGroupChecked atomically checks whether deleting group id would lower
// effective remote approval for any device before removing the group.
func (s *Store) DeleteGroupChecked(ctx context.Context, id string, hasApprovalPerm bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockApprovalHierarchyTx(ctx, tx); err != nil {
		return err
	}
	if !hasApprovalPerm {
		lowers, err := wouldLowerRemoteApprovalOnDeleteTx(ctx, tx, models.ScopeGroup, id)
		if err != nil {
			return err
		}
		if lowers {
			return ErrApprovalPermissionRequired
		}
	}
	if err := rejectProposalsForGroupTx(ctx, tx, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM device_groups WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// DeleteClientChecked atomically checks whether deleting client id would lower
// effective remote approval for any device before removing the client.
func (s *Store) DeleteClientChecked(ctx context.Context, id string, hasApprovalPerm bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockApprovalHierarchyTx(ctx, tx); err != nil {
		return err
	}
	if !hasApprovalPerm {
		lowers, err := wouldLowerRemoteApprovalOnDeleteTx(ctx, tx, models.ScopeClient, id)
		if err != nil {
			return err
		}
		if lowers {
			return ErrApprovalPermissionRequired
		}
	}
	if err := deleteSiteEnrollTokens(ctx, tx, `SELECT id FROM sites WHERE client_id=$1`, id); err != nil {
		return err
	}
	if err := rejectProposalsForClientTx(ctx, tx, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM clients WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const remoteApprovalProposalCols = `id, scope_type, target_id, agent_ids::text[], required, reason, status, proposed_by, decided_by, result, created_at, expires_at, decided_at`

func scanRemoteApprovalProposal(row pgx.Row) (*models.RemoteApprovalProposal, error) {
	var p models.RemoteApprovalProposal
	var result []byte
	err := row.Scan(&p.ID, &p.ScopeType, &p.TargetID, &p.AgentIDs, &p.Required, &p.Reason, &p.Status,
		&p.ProposedBy, &p.DecidedBy, &result, &p.CreatedAt, &p.ExpiresAt, &p.DecidedAt)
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
// any client, site, department, or device policy. Inside a serialized
// transaction it expires stale proposals, supersedes an earlier open proposal
// from the same actor on the same target, and enforces both a per-proposer cap
// (20) and a global cap (500).
func (s *Store) CreateRemoteApprovalProposal(ctx context.Context, p *models.RemoteApprovalProposal) (*models.RemoteApprovalProposal, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, remoteApprovalProposalLockID); err != nil {
		return nil, err
	}
	// Expire stale waiting rows first so they never occupy queue capacity.
	if _, err := tx.Exec(ctx, `UPDATE remote_approval_proposals
		SET status='rejected', decided_by='system:expired', decided_at=now()
		WHERE status='awaiting_approval' AND expires_at <= now()`); err != nil {
		return nil, err
	}
	var agentIDs []string
	if len(p.AgentIDs) > 0 {
		agentIDs = slices.Clone(p.AgentIDs)
		slices.Sort(agentIDs)
	} else {
		agentIDs = []string{}
	}
	// Supersede any open proposal from the same actor on the exact same target.
	if p.ScopeType == models.ScopeAgent {
		if _, err := tx.Exec(ctx, `UPDATE remote_approval_proposals
			SET status='rejected', decided_by='system:superseded', decided_at=now()
			WHERE status='awaiting_approval' AND proposed_by=$1 AND scope_type='agent' AND agent_ids=$2::uuid[]`,
			p.ProposedBy, agentIDs); err != nil {
			return nil, err
		}
	} else if p.TargetID != nil && *p.TargetID != "" {
		if _, err := tx.Exec(ctx, `UPDATE remote_approval_proposals
			SET status='rejected', decided_by='system:superseded', decided_at=now()
			WHERE status='awaiting_approval' AND proposed_by=$1 AND scope_type=$2 AND target_id=$3`,
			p.ProposedBy, p.ScopeType, *p.TargetID); err != nil {
			return nil, err
		}
	}
	var actorOpen, totalOpen int
	if err := tx.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE proposed_by=$1),
		count(*)
		FROM remote_approval_proposals
		WHERE status='awaiting_approval' AND expires_at > now()`, p.ProposedBy).Scan(&actorOpen, &totalOpen); err != nil {
		return nil, err
	}
	if actorOpen >= MaxPendingRemoteApprovalProposalsPerActor || totalOpen >= MaxPendingRemoteApprovalProposals {
		return nil, ErrTooManyProposals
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

// remoteApprovalProposalVisibleSQL filters proposals in SQL before LIMIT using
// the exact complete-control semantics of ScopeAllowedForUser and agentVisible.
// Parameter $1 is scopeArg(scopeUserID) (NULL when unrestricted).
const remoteApprovalProposalVisibleSQL = `($1::uuid IS NULL
	OR NOT EXISTS (SELECT 1 FROM user_scopes WHERE user_id = $1)
	OR (p.scope_type = 'client'
		AND EXISTS (SELECT 1 FROM clients c WHERE c.id = p.target_id)
		AND EXISTS (SELECT 1 FROM user_scopes us WHERE us.user_id = $1 AND us.scope_type = 'client' AND us.scope_id = p.target_id))
	OR (p.scope_type = 'site'
		AND EXISTS (SELECT 1 FROM sites si WHERE si.id = p.target_id)
		AND EXISTS (SELECT 1 FROM user_scopes us WHERE us.user_id = $1 AND (
			(us.scope_type = 'site' AND us.scope_id = p.target_id)
			OR (us.scope_type = 'client' AND us.scope_id = (SELECT client_id FROM sites WHERE id = p.target_id)))))
	OR (p.scope_type = 'group'
		AND EXISTS (SELECT 1 FROM device_groups g WHERE g.id = p.target_id)
		AND EXISTS (SELECT 1 FROM user_scopes us WHERE us.user_id = $1 AND (
			(us.scope_type = 'group' AND us.scope_id = p.target_id)
			OR (us.scope_type = 'site' AND us.scope_id = (SELECT site_id FROM device_groups WHERE id = p.target_id))
			OR (us.scope_type = 'client' AND us.scope_id = (SELECT si.client_id FROM device_groups g JOIN sites si ON si.id = g.site_id WHERE g.id = p.target_id)))))
	OR (p.scope_type = 'agent'
		AND cardinality(p.agent_ids) > 0
		AND NOT EXISTS (
			SELECT 1 FROM unnest(p.agent_ids) AS aid
			WHERE NOT EXISTS (
				SELECT 1 FROM agents a WHERE a.id = aid AND EXISTS (
					SELECT 1 FROM user_scopes us WHERE us.user_id = $1 AND (
						(us.scope_type = 'agent'  AND us.scope_id = a.id)
						OR (us.scope_type = 'group'  AND us.scope_id = a.group_id)
						OR (us.scope_type = 'site'   AND us.scope_id = a.site_id)
						OR (us.scope_type = 'client' AND us.scope_id = (SELECT s.client_id FROM sites s WHERE s.id = a.site_id))
					)
				)
			)
		))
)`

// ListRemoteApprovalProposalsForUser returns proposals visible to scopeUserID
// (empty = unrestricted) and within allowedScopes, applying both tenant scope
// and scope-type filtering in SQL BEFORE LIMIT so no tenant can starve another
// and no full-fleet scan is needed.
func (s *Store) ListRemoteApprovalProposalsForUser(ctx context.Context, scopeUserID, status string, allowedScopes []string, limit int) ([]models.RemoteApprovalProposal, error) {
	if len(allowedScopes) == 0 {
		return []models.RemoteApprovalProposal{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var (
		rows pgx.Rows
		err  error
	)
	if status != "" {
		extra := ""
		if status == "awaiting_approval" {
			extra = " AND p.expires_at > now()"
		}
		rows, err = s.pool.Query(ctx, `SELECT `+remoteApprovalProposalCols+` FROM remote_approval_proposals p
			WHERE `+remoteApprovalProposalVisibleSQL+`
			  AND p.scope_type = ANY($2::text[])
			  AND p.status = $3`+extra+`
			ORDER BY p.created_at DESC LIMIT $4`,
			scopeArg(scopeUserID), allowedScopes, status, limit)
	} else {
		rows, err = s.pool.Query(ctx, `SELECT `+remoteApprovalProposalCols+` FROM remote_approval_proposals p
			WHERE `+remoteApprovalProposalVisibleSQL+`
			  AND p.scope_type = ANY($2::text[])
			  AND (p.status <> 'awaiting_approval' OR p.expires_at > now())
			ORDER BY (p.status = 'awaiting_approval') DESC, p.created_at DESC LIMIT $3`,
			scopeArg(scopeUserID), allowedScopes, limit)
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

// ListRemoteApprovalProposals returns proposals without user scope filtering.
func (s *Store) ListRemoteApprovalProposals(ctx context.Context, status string, limit int) ([]models.RemoteApprovalProposal, error) {
	allScopes := []string{models.ScopeClient, models.ScopeSite, models.ScopeGroup, models.ScopeAgent}
	return s.ListRemoteApprovalProposalsForUser(ctx, "", status, allScopes, limit)
}

// ApplyRemoteApprovalProposal atomically claims a waiting proposal, locks its
// target row(s) FOR UPDATE, re-verifies target existence, tenant scope, and
// ancestor protection, applies the remote_approval_required update, and marks
// the proposal completed — all in a single database transaction so proposals
// never stall in an intermediate 'approved' state and TOCTOU races are closed.
func (s *Store) ApplyRemoteApprovalProposal(ctx context.Context, id, decidedBy, scopeUserID string) (*RemoteApprovalApplyResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockApprovalHierarchyTx(ctx, tx); err != nil {
		return nil, err
	}

	var (
		p       models.RemoteApprovalProposal
		rawRes  []byte
		expired bool
	)
	err = tx.QueryRow(ctx, `SELECT `+remoteApprovalProposalCols+`, (expires_at <= now())
		FROM remote_approval_proposals WHERE id=$1 FOR UPDATE`, id).Scan(
		&p.ID, &p.ScopeType, &p.TargetID, &p.AgentIDs, &p.Required, &p.Reason, &p.Status,
		&p.ProposedBy, &p.DecidedBy, &rawRes, &p.CreatedAt, &p.ExpiresAt, &p.DecidedAt, &expired)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if p.AgentIDs == nil {
		p.AgentIDs = []string{}
	}
	p.Result = json.RawMessage(rawRes)
	if p.Status != "awaiting_approval" {
		return nil, ErrConflict
	}
	if expired {
		if _, err := tx.Exec(ctx, `UPDATE remote_approval_proposals
			SET status='rejected', decided_by='system:expired', decided_at=now()
			WHERE id=$1 AND status='awaiting_approval'`, id); err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return nil, ErrConflict
	}

	res := &RemoteApprovalApplyResult{}
	var resultPayload any
	switch p.ScopeType {
	case models.ScopeClient, models.ScopeSite, models.ScopeGroup:
		if p.TargetID == nil || *p.TargetID == "" {
			return nil, ErrNotFound
		}
		name, prev, err := lockScopeRemoteApprovalTx(ctx, tx, p.ScopeType, *p.TargetID)
		if err != nil {
			return nil, err
		}
		if scopeUserID != "" {
			ok, err := scopeAllowedForUserTx(ctx, tx, scopeUserID, p.ScopeType, *p.TargetID)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, ErrNotFound
			}
			weakens, err := wouldWeakenAncestorApprovalTx(ctx, tx, scopeUserID, p.ScopeType, *p.TargetID, nil, p.Required)
			if err != nil {
				return nil, err
			}
			if weakens {
				return nil, ErrAncestorApprovalRequired
			}
		}
		applied, err := updateScopeRemoteApprovalTx(ctx, tx, p.ScopeType, *p.TargetID, p.Required)
		if err != nil {
			return nil, err
		}
		res.TargetName = name
		res.Previous = prev
		res.AppliedValue = applied
		resultPayload = map[string]any{"scope_type": p.ScopeType, "target_id": *p.TargetID}
	case models.ScopeAgent:
		if len(p.AgentIDs) == 0 {
			return nil, ErrNotFound
		}
		changes, err := lockScopedAgentsForApprovalTx(ctx, tx, p.AgentIDs, scopeUserID)
		if err != nil {
			return nil, err
		}
		if scopeUserID != "" {
			weakens, err := wouldWeakenAncestorApprovalTx(ctx, tx, scopeUserID, models.ScopeAgent, "", p.AgentIDs, p.Required)
			if err != nil {
				return nil, err
			}
			if weakens {
				return nil, ErrAncestorApprovalRequired
			}
		}
		ct, err := tx.Exec(ctx, `UPDATE agents SET remote_approval_required=$2 WHERE id = ANY($1::uuid[])`, p.AgentIDs, p.Required)
		if err != nil {
			return nil, err
		}
		if ct.RowsAffected() != int64(len(p.AgentIDs)) {
			return nil, ErrNotFound
		}
		res.AgentChanges = changes
		res.AppliedValue = p.Required
		resultPayload = map[string]any{"updated": len(changes)}
	default:
		return nil, fmt.Errorf("invalid proposal scope: %s", p.ScopeType)
	}

	body, err := json.Marshal(resultPayload)
	if err != nil {
		return nil, err
	}
	completed, err := scanRemoteApprovalProposal(tx.QueryRow(ctx, `UPDATE remote_approval_proposals
		SET status='completed', decided_by=$2, decided_at=now(), result=$3
		WHERE id=$1 AND status='awaiting_approval' RETURNING `+remoteApprovalProposalCols,
		id, decidedBy, body))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	res.Proposal = completed
	return res, nil
}

// RejectRemoteApprovalProposal discards a non-expired waiting proposal without
// applying it.
func (s *Store) RejectRemoteApprovalProposal(ctx context.Context, id, decidedBy string) error {
	ct, err := s.pool.Exec(ctx, `UPDATE remote_approval_proposals
		SET status='rejected', decided_by=$2, decided_at=$3
		WHERE id=$1 AND status='awaiting_approval' AND expires_at > now()`, id, decidedBy, time.Now())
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

// rejectProposalsForClientTx auto-rejects any waiting proposals targeting the
// deleted client, its sites, or its departments so orphaned proposals do not
// linger in reviewers' queues.
func rejectProposalsForClientTx(ctx context.Context, tx pgx.Tx, clientID string) error {
	_, err := tx.Exec(ctx, `UPDATE remote_approval_proposals
		SET status='rejected', decided_by='system:target_deleted', decided_at=now()
		WHERE status='awaiting_approval' AND (
			(scope_type='client' AND target_id=$1::uuid)
			OR (scope_type='site' AND target_id IN (SELECT id FROM sites WHERE client_id=$1::uuid))
			OR (scope_type='group' AND target_id IN (SELECT g.id FROM device_groups g JOIN sites s ON s.id=g.site_id WHERE s.client_id=$1::uuid))
		)`, clientID)
	return err
}

func rejectProposalsForSiteTx(ctx context.Context, tx pgx.Tx, siteID string) error {
	_, err := tx.Exec(ctx, `UPDATE remote_approval_proposals
		SET status='rejected', decided_by='system:target_deleted', decided_at=now()
		WHERE status='awaiting_approval' AND (
			(scope_type='site' AND target_id=$1::uuid)
			OR (scope_type='group' AND target_id IN (SELECT id FROM device_groups WHERE site_id=$1::uuid))
		)`, siteID)
	return err
}

func rejectProposalsForGroupTx(ctx context.Context, tx pgx.Tx, groupID string) error {
	_, err := tx.Exec(ctx, `UPDATE remote_approval_proposals
		SET status='rejected', decided_by='system:target_deleted', decided_at=now()
		WHERE status='awaiting_approval' AND scope_type='group' AND target_id=$1::uuid`, groupID)
	return err
}

func rejectProposalsForAgentTx(ctx context.Context, tx pgx.Tx, agentID string) error {
	_, err := tx.Exec(ctx, `UPDATE remote_approval_proposals
		SET status='rejected', decided_by='system:target_deleted', decided_at=now()
		WHERE status='awaiting_approval' AND scope_type='agent' AND $1::uuid = ANY(agent_ids)`, agentID)
	return err
}
