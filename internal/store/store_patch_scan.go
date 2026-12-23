package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
)

var ErrPatchScanBusy = errors.New("patch scan already pending")

const PatchScanTimeout = 6 * time.Minute

// The trailing now() is the database clock that wrote every timestamp in the
// row; deadlines and ages are judged against it, never against this server's.
const patchScanStateCols = `request_id, refresh_metadata, status, last_attempt, deadline, last_success, last_metadata_refresh, scan_mode, error_code, consecutive_failures, now()`

func readPatchScanState(row interface{ Scan(...any) error }) (*models.PatchScanState, time.Time, error) {
	s := &models.PatchScanState{}
	var dbNow time.Time
	err := row.Scan(&s.RequestID, &s.RefreshMetadata, &s.Status, &s.LastAttempt, &s.Deadline, &s.LastSuccess, &s.LastMetadataRefresh, &s.ScanMode, &s.ErrorCode, &s.ConsecutiveFailures, &dbNow)
	if err != nil {
		return nil, time.Time{}, err
	}
	s.Freshness = models.PatchFreshness(s, dbNow)
	return s, dbNow, nil
}

// recordPatchScanFailure keeps a scan that failed in the device's history
// (docs/29-device-history.md), in the transaction that ends the scan.
func recordPatchScanFailure(ctx context.Context, tx pgx.Tx, agentID, code string) error {
	_, err := tx.Exec(ctx, `INSERT INTO device_events (agent_id, kind, detail)
 VALUES ($1, 'patch_scan_failed', jsonb_build_object('error_code', $2::text))`, agentID, code)
	return err
}

// ExpirePatchScans releases abandoned requests before polling or scheduling,
// and keeps each in its device's history.
func (s *Store) ExpirePatchScans(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `WITH expired AS (
 UPDATE agent_patch_scan_state SET status='timed_out', error_code='timeout', deadline=NULL, consecutive_failures=consecutive_failures+1
 WHERE status='pending' AND deadline<=now() RETURNING agent_id
) INSERT INTO device_events (agent_id, kind, detail)
 SELECT agent_id, 'patch_scan_failed', jsonb_build_object('error_code', 'timeout') FROM expired`)
	return err
}

func (s *Store) GetPatchScanState(ctx context.Context, agentID string) (*models.PatchScanState, error) {
	if err := s.ExpirePatchScans(ctx); err != nil {
		return nil, err
	}
	state, _, err := readPatchScanState(s.pool.QueryRow(ctx, `SELECT `+patchScanStateCols+` FROM agent_patch_scan_state WHERE agent_id=$1`, agentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return &models.PatchScanState{Status: "unknown", ScanMode: protocol.PatchScanLegacy, Freshness: "unknown"}, nil
	}
	return state, err
}

// ReservePatchScan atomically claims the only pending slot for this device.
func (s *Store) ReservePatchScan(ctx context.Context, agentID, requestID string, refresh bool) error {
	if err := s.ExpirePatchScans(ctx); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO agent_patch_scan_state(agent_id,request_id,refresh_metadata,status,last_attempt,deadline)
 VALUES($1,$2,$3,'pending',now(),now()+$4::interval)
 ON CONFLICT(agent_id) DO UPDATE SET request_id=EXCLUDED.request_id,refresh_metadata=EXCLUDED.refresh_metadata,
 status='pending',last_attempt=now(),deadline=EXCLUDED.deadline,error_code=''
 WHERE agent_patch_scan_state.status<>'pending'`, agentID, requestID, refresh, PatchScanTimeout.String())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrPatchScanBusy
	}
	return nil
}

// FailPatchScan releases only this request, never a newer reservation.
func (s *Store) FailPatchScan(ctx context.Context, agentID, requestID, code string) error {
	code = protocol.SafePatchScanError(code)
	// A scan that failed is kept in the device's history; one cut short by the
	// device going offline is not, since the history already shows that.
	_, err := s.pool.Exec(ctx, `WITH upd AS (
 UPDATE agent_patch_scan_state SET status=CASE WHEN $3='offline' THEN 'offline' ELSE 'failed' END,
 deadline=NULL,error_code=$3,consecutive_failures=consecutive_failures+1
 WHERE agent_id=$1 AND request_id=$2 AND status='pending' RETURNING agent_id
) INSERT INTO device_events (agent_id, kind, detail)
 SELECT agent_id, 'patch_scan_failed', jsonb_build_object('error_code', $3::text) FROM upd WHERE $3::text <> 'offline'`,
		agentID, requestID, code)
	return err
}

// ReleaseOfflinePatchScan is called only when the current hub lease disconnects.
func (s *Store) ReleaseOfflinePatchScan(ctx context.Context, agentID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE agent_patch_scan_state SET status='offline',deadline=NULL,error_code='offline',consecutive_failures=consecutive_failures+1 WHERE agent_id=$1 AND status='pending'`, agentID)
	return err
}
