package store

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	migrationLockID           int64 = 0x524d4d5f4d494752 // "RMM_MIGR"
	migrationLockTimeout            = 30 * time.Second
	migrationStatementTimeout       = 4 * time.Minute
	migrationRollbackTimeout        = 5 * time.Second
)

type migration struct {
	version int64
	name    string
	sql     string
}

type appliedMigration struct {
	version  int64
	name     string
	checksum *string
}

//go:embed migrations/001_baseline.sql
var migrationV1SQL string

//go:embed migrations/002_pending_totp_secret.sql
var migrationV2SQL string

//go:embed migrations/003_email_notifications.sql
var migrationV3SQL string

//go:embed migrations/004_user_email_permission.sql
var migrationV4SQL string

//go:embed migrations/005_user_disable.sql
var migrationV5SQL string

//go:embed migrations/006_user_scope_integrity.sql
var migrationV6SQL string

//go:embed migrations/007_script_categories.sql
var migrationV7SQL string

//go:embed migrations/008_alert_reliability.sql
var migrationV8SQL string

//go:embed migrations/009_alert_observation_identity.sql
var migrationV9SQL string

//go:embed migrations/010_enroll_token_department.sql
var migrationV10SQL string

//go:embed migrations/011_ai_config_proposals.sql
var migrationV11SQL string

//go:embed migrations/012_audit_append_only.sql
var migrationV12SQL string

//go:embed migrations/013_oidc_login.sql
var migrationV13SQL string

//go:embed migrations/014_device_operations.sql
var migrationV14SQL string

//go:embed migrations/015_oauth_sso.sql
var migrationV15SQL string

//go:embed migrations/016_oauth_app_controls.sql
var migrationV16SQL string

//go:embed migrations/017_email_verification.sql
var migrationV17SQL string

//go:embed migrations/018_totp_replay.sql
var migrationV18SQL string

//go:embed migrations/019_oidc_browser_handoff.sql
var migrationV19SQL string

//go:embed migrations/020_remote_shares.sql
var migrationV20SQL string

//go:embed migrations/021_remote_share_reentry.sql
var migrationV21SQL string

//go:embed migrations/022_user_sso_required.sql
var migrationV22SQL string

//go:embed migrations/023_mass_enrollment.sql
var migrationV23SQL string

//go:embed migrations/024_user_meshcentral_account.sql
var migrationV24SQL string

//go:embed migrations/025_schedule_timezones.sql
var migrationV25SQL string

//go:embed migrations/026_ai_autonomy.sql
var migrationV26SQL string

//go:embed migrations/027_admin_ai_autonomy.sql
var migrationV27SQL string

//go:embed migrations/028_alert_rules.sql
var migrationV28SQL string

//go:embed migrations/029_script_variables.sql
var migrationV29SQL string

//go:embed migrations/030_script_variable_names.sql
var migrationV30SQL string

//go:embed migrations/031_script_variable_proposals.sql
var migrationV31SQL string

//go:embed migrations/032_policy_activation.sql
var migrationV32SQL string

//go:embed migrations/033_policy_targeting.sql
var migrationV33SQL string

//go:embed migrations/034_logged_in_user.sql
var migrationV34SQL string

//go:embed migrations/035_last_logged_in_user.sql
var migrationV35SQL string

//go:embed migrations/036_last_boot.sql
var migrationV36SQL string

//go:embed migrations/037_monitoring_attachments.sql
var migrationV37SQL string

//go:embed migrations/038_edit_proposals.sql
var migrationV38SQL string

//go:embed migrations/039_audit_chain_transaction_time.sql
var migrationV39SQL string

//go:embed migrations/040_check_timeout_policy.sql
var migrationV40SQL string

//go:embed migrations/041_alert_email_safety.sql
var migrationV41SQL string

//go:embed migrations/042_remote_e2e.sql
var migrationV42SQL string

//go:embed migrations/043_remote_e2e_key_review.sql
var migrationV43SQL string

//go:embed migrations/044_notification_delivery_context.sql
var migrationV44SQL string

//go:embed migrations/045_task_last_run_index.sql
var migrationV45SQL string

//go:embed migrations/046_macos_device_name.sql
var migrationV46SQL string

//go:embed migrations/047_job_task_timeout.sql
var migrationV47SQL string

//go:embed migrations/048_reboot_status.sql
var migrationV48SQL string

//go:embed migrations/049_patch_scan_state.sql
var migrationV49SQL string

//go:embed migrations/050_client_site_notification_routing.sql
var migrationV50SQL string

//go:embed migrations/051_check_failure_tasks.sql
var migrationV51SQL string

//go:embed migrations/052_remote_approval_and_branding.sql
var migrationV52SQL string

//go:embed migrations/053_remote_approval_proposals.sql
var migrationV53SQL string

//go:embed migrations/054_chat_session_pin.sql
var migrationV54SQL string

//go:embed migrations/055_device_events.sql
var migrationV55SQL string

//go:embed migrations/056_patch_install_request.sql
var migrationV56SQL string

var migrations = []migration{
	{version: 1, name: "baseline", sql: migrationV1SQL},
	{version: 2, name: "pending_totp_secret", sql: migrationV2SQL},
	{version: 3, name: "email_notifications", sql: migrationV3SQL},
	{version: 4, name: "user_email_permission", sql: migrationV4SQL},
	{version: 5, name: "user_disable", sql: migrationV5SQL},
	{version: 6, name: "user_scope_integrity", sql: migrationV6SQL},
	{version: 7, name: "script_categories", sql: migrationV7SQL},
	{version: 8, name: "alert_reliability", sql: migrationV8SQL},
	{version: 9, name: "alert_observation_identity", sql: migrationV9SQL},
	{version: 10, name: "enroll_token_department", sql: migrationV10SQL},
	{version: 11, name: "ai_config_proposals", sql: migrationV11SQL},
	{version: 12, name: "audit_append_only", sql: migrationV12SQL},
	{version: 13, name: "oidc_login", sql: migrationV13SQL},
	{version: 14, name: "device_operations", sql: migrationV14SQL},
	{version: 15, name: "oauth_sso", sql: migrationV15SQL},
	{version: 16, name: "oauth_app_controls", sql: migrationV16SQL},
	{version: 17, name: "email_verification", sql: migrationV17SQL},
	{version: 18, name: "totp_replay", sql: migrationV18SQL},
	{version: 19, name: "oidc_browser_handoff", sql: migrationV19SQL},
	{version: 20, name: "remote_shares", sql: migrationV20SQL},
	{version: 21, name: "remote_share_reentry", sql: migrationV21SQL},
	{version: 22, name: "user_sso_required", sql: migrationV22SQL},
	{version: 23, name: "mass_enrollment", sql: migrationV23SQL},
	{version: 24, name: "user_meshcentral_account", sql: migrationV24SQL},
	{version: 25, name: "schedule_timezones", sql: migrationV25SQL},
	{version: 26, name: "ai_autonomy", sql: migrationV26SQL},
	{version: 27, name: "admin_ai_autonomy", sql: migrationV27SQL},
	{version: 28, name: "alert_rules", sql: migrationV28SQL},
	{version: 29, name: "script_variables", sql: migrationV29SQL},
	{version: 30, name: "script_variable_names", sql: migrationV30SQL},
	{version: 31, name: "script_variable_proposals", sql: migrationV31SQL},
	{version: 32, name: "policy_activation", sql: migrationV32SQL},
	{version: 33, name: "policy_targeting", sql: migrationV33SQL},
	{version: 34, name: "logged_in_user", sql: migrationV34SQL},
	{version: 35, name: "last_logged_in_user", sql: migrationV35SQL},
	{version: 36, name: "last_boot", sql: migrationV36SQL},
	{version: 37, name: "monitoring_attachments", sql: migrationV37SQL},
	{version: 38, name: "edit_proposals", sql: migrationV38SQL},
	{version: 39, name: "audit_chain_transaction_time", sql: migrationV39SQL},
	{version: 40, name: "check_timeout_policy", sql: migrationV40SQL},
	{version: 41, name: "alert_email_safety", sql: migrationV41SQL},
	{version: 42, name: "remote_e2e", sql: migrationV42SQL},
	{version: 43, name: "remote_e2e_key_review", sql: migrationV43SQL},
	{version: 44, name: "notification_delivery_context", sql: migrationV44SQL},
	{version: 45, name: "task_last_run_index", sql: migrationV45SQL},
	{version: 46, name: "macos_device_name", sql: migrationV46SQL},
	{version: 47, name: "job_task_timeout", sql: migrationV47SQL},
	{version: 48, name: "reboot_status", sql: migrationV48SQL},
	{version: 49, name: "patch_scan_state", sql: migrationV49SQL},
	{version: 50, name: "client_site_notification_routing", sql: migrationV50SQL},
	{version: 51, name: "check_failure_tasks", sql: migrationV51SQL},
	{version: 52, name: "remote_approval_and_branding", sql: migrationV52SQL},
	{version: 53, name: "remote_approval_proposals", sql: migrationV53SQL},
	{version: 54, name: "chat_session_pin", sql: migrationV54SQL},
	{version: 55, name: "device_events", sql: migrationV55SQL},
	{version: 56, name: "patch_install_request", sql: migrationV56SQL},
}

// Migrate applies pending migrations atomically. The transaction-scoped lock
// serializes startup across server replicas and is released on commit or rollback.
func (s *Store) Migrate(ctx context.Context) (err error) {
	return s.migrate(ctx, migrations)
}

func (s *Store) migrate(ctx context.Context, definitions []migration) (err error) {
	if err := validateMigrationDefinitions(definitions); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin migrations: %w", err)
	}
	defer func() {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), migrationRollbackTimeout)
		defer cancel()
		if rollbackErr := tx.Rollback(rollbackCtx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			err = errors.Join(err, fmt.Errorf("rollback migrations: %w", rollbackErr))
		}
	}()

	if _, err = tx.Exec(ctx, fmt.Sprintf(`SET LOCAL lock_timeout = '%dms'`, migrationLockTimeout.Milliseconds())); err != nil {
		return fmt.Errorf("configure migration lock timeout: %w", err)
	}
	if _, err = tx.Exec(ctx, fmt.Sprintf(`SET LOCAL statement_timeout = '%dms'`, migrationStatementTimeout.Milliseconds())); err != nil {
		return fmt.Errorf("configure migration statement timeout: %w", err)
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLockID); err != nil {
		return fmt.Errorf("acquire migration advisory lock within %s: %w", migrationLockTimeout, err)
	}
	var versionTableExists bool
	if err = tx.QueryRow(ctx, `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&versionTableExists); err != nil {
		return fmt.Errorf("detect schema_migrations: %w", err)
	}
	if !versionTableExists {
		if err := validatePreMigrationSchema(ctx, tx); err != nil {
			return err
		}
	}
	if !versionTableExists {
		if _, err = tx.Exec(ctx, `CREATE TABLE schema_migrations (
			version BIGINT PRIMARY KEY,
			name TEXT NOT NULL,
			checksum TEXT NOT NULL,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`); err != nil {
			return fmt.Errorf("create schema_migrations: %w", err)
		}
	} else {
		var checksumColumnExists bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema=current_schema() AND table_name='schema_migrations' AND column_name='checksum'
		)`).Scan(&checksumColumnExists); err != nil {
			return fmt.Errorf("inspect schema_migrations checksum: %w", err)
		}
		// Upgrade the short-lived pre-checksum runner without invalidating databases
		// that already recorded v1 or v2. Missing checksums are trusted once, under
		// the advisory lock, then made mandatory for every subsequent startup.
		if !checksumColumnExists {
			if _, err = tx.Exec(ctx, `ALTER TABLE schema_migrations ADD COLUMN checksum TEXT`); err != nil {
				return fmt.Errorf("add schema_migrations checksum: %w", err)
			}
		}
	}

	applied, err := appliedMigrations(ctx, tx)
	if err != nil {
		return err
	}
	if err := validateAppliedMigrations(applied, definitions); err != nil {
		return err
	}
	for i, a := range applied {
		if a.checksum != nil {
			continue
		}
		checksum := migrationChecksum(definitions[i])
		if _, err = tx.Exec(ctx, `UPDATE schema_migrations SET checksum=$2 WHERE version=$1 AND checksum IS NULL`, a.version, checksum); err != nil {
			return fmt.Errorf("backfill checksum for migration %d (%s): %w", a.version, a.name, err)
		}
	}
	var checksumNullable bool
	if err = tx.QueryRow(ctx, `SELECT is_nullable='YES' FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='schema_migrations' AND column_name='checksum'`).Scan(&checksumNullable); err != nil {
		return fmt.Errorf("inspect schema_migrations checksum nullability: %w", err)
	}
	if checksumNullable {
		if _, err = tx.Exec(ctx, `ALTER TABLE schema_migrations ALTER COLUMN checksum SET NOT NULL`); err != nil {
			return fmt.Errorf("require schema_migrations checksum: %w", err)
		}
	}

	for _, m := range definitions[len(applied):] {
		if _, err = tx.Exec(ctx, m.sql); err != nil {
			return fmt.Errorf("apply migration %d (%s): %w", m.version, m.name, err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO schema_migrations (version, name, checksum) VALUES ($1, $2, $3)`, m.version, m.name, migrationChecksum(m)); err != nil {
			return fmt.Errorf("record migration %d (%s): %w", m.version, m.name, err)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migrations: %w", err)
	}
	return nil
}

func validateMigrationDefinitions(definitions []migration) error {
	for i, m := range definitions {
		expected := int64(i + 1)
		if m.version != expected {
			return fmt.Errorf("migration definitions must be contiguous: expected version %d, got %d", expected, m.version)
		}
		if m.name == "" || m.sql == "" {
			return fmt.Errorf("migration %d must have a name and SQL", m.version)
		}
	}
	return nil
}

func validateAppliedMigrations(applied []appliedMigration, definitions []migration) error {
	for i, a := range applied {
		if a.version < 1 || a.version > int64(len(definitions)) {
			return fmt.Errorf("database has unknown migration %d (%s)", a.version, a.name)
		}
		expectedVersion := int64(i + 1)
		if a.version != expectedVersion {
			return fmt.Errorf("database migration history has a gap: expected version %d, got %d", expectedVersion, a.version)
		}
		known := definitions[i]
		if a.name != known.name {
			return fmt.Errorf("migration %d name mismatch: database=%q binary=%q", a.version, a.name, known.name)
		}
		if a.checksum != nil {
			expectedChecksum := migrationChecksum(known)
			if *a.checksum != expectedChecksum {
				return fmt.Errorf("migration %d (%s) checksum mismatch: database=%q binary=%q", a.version, a.name, *a.checksum, expectedChecksum)
			}
		}
	}
	return nil
}

func migrationChecksum(m migration) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(m.sql)))
}

func validatePreMigrationSchema(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `
		WITH required(table_name, column_name, udt_name, nullable) AS (VALUES
			('users',  'id',            'uuid', 'NO'),
			('users',  'username',      'text', 'NO'),
			('users',  'password_hash', 'text', 'NO'),
			('agents', 'id',            'uuid', 'NO'),
			('agents', 'token_hash',    'text', 'NO'),
			('jobs',   'id',            'uuid', 'NO'),
			('jobs',   'agent_id',      'uuid', 'NO')
		)
		SELECT r.table_name, r.column_name, r.udt_name, r.nullable
		FROM required r
		WHERE EXISTS (
			SELECT 1 FROM information_schema.tables t
			WHERE t.table_schema=current_schema() AND t.table_name=r.table_name
		) AND NOT EXISTS (
			SELECT 1 FROM information_schema.columns c
			WHERE c.table_schema=current_schema() AND c.table_name=r.table_name
			  AND c.column_name=r.column_name AND c.udt_name=r.udt_name AND c.is_nullable=r.nullable
		)
		ORDER BY r.table_name, r.column_name`)
	if err != nil {
		return fmt.Errorf("validate pre-migration schema: %w", err)
	}
	defer rows.Close()

	var incompatible []string
	for rows.Next() {
		var table, column, typ, nullable string
		if err := rows.Scan(&table, &column, &typ, &nullable); err != nil {
			return fmt.Errorf("scan pre-migration schema validation: %w", err)
		}
		incompatible = append(incompatible, fmt.Sprintf("%s.%s %s nullable=%s", table, column, typ, nullable))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("validate pre-migration schema: %w", err)
	}
	if len(incompatible) > 0 {
		return fmt.Errorf("pre-migration schema is incompatible; missing or mismatched required columns: %v", incompatible)
	}
	return nil
}

func appliedMigrations(ctx context.Context, tx pgx.Tx) ([]appliedMigration, error) {
	rows, err := tx.Query(ctx, `SELECT version, name, checksum FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer rows.Close()

	var applied []appliedMigration
	for rows.Next() {
		var a appliedMigration
		if err := rows.Scan(&a.version, &a.name, &a.checksum); err != nil {
			return nil, fmt.Errorf("scan schema_migrations: %w", err)
		}
		applied = append(applied, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	return applied, nil
}
