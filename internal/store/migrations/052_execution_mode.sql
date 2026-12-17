-- Execution mode: the privilege tier a script runs in (issue #349).
--
-- elevated runs with the agent's own rights (SYSTEM on Windows, root on Linux
-- and macOS); sandboxed is for scripts that need not change the operating
-- system. Scripts, tasks, script checks and jobs each carry one. A job copies
-- it when it is created, so what an approver read is what runs.
--
-- Every row that exists now is elevated: it ran with full rights until today,
-- and nothing may change silently. That is also the column default, so a row
-- written by a server binary that predates this migration (one still running
-- while a deployment rolls) keeps the meaning that binary gave it. Code that
-- knows about the column always writes the mode explicitly, and chooses
-- sandboxed unless told otherwise.
ALTER TABLE scripts
    ADD COLUMN IF NOT EXISTS execution_mode TEXT NOT NULL DEFAULT 'elevated';
ALTER TABLE scripts DROP CONSTRAINT IF EXISTS scripts_execution_mode_valid;
ALTER TABLE scripts ADD CONSTRAINT scripts_execution_mode_valid
    CHECK (execution_mode IN ('sandboxed', 'elevated'));

ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS execution_mode TEXT NOT NULL DEFAULT 'elevated';
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_execution_mode_valid;
ALTER TABLE tasks ADD CONSTRAINT tasks_execution_mode_valid
    CHECK (execution_mode IN ('sandboxed', 'elevated'));

ALTER TABLE checks
    ADD COLUMN IF NOT EXISTS execution_mode TEXT NOT NULL DEFAULT 'elevated';
ALTER TABLE checks DROP CONSTRAINT IF EXISTS checks_execution_mode_valid;
ALTER TABLE checks ADD CONSTRAINT checks_execution_mode_valid
    CHECK (execution_mode IN ('sandboxed', 'elevated'));

ALTER TABLE jobs
    ADD COLUMN IF NOT EXISTS execution_mode TEXT NOT NULL DEFAULT 'elevated';
ALTER TABLE jobs DROP CONSTRAINT IF EXISTS jobs_execution_mode_valid;
ALTER TABLE jobs ADD CONSTRAINT jobs_execution_mode_valid
    CHECK (execution_mode IN ('sandboxed', 'elevated'));

-- A check that is not a script check, and a job that is not a script run
-- (a built-in device query), run no script, so there is no privilege to grant.
-- They are sandboxed rather than inheriting the legacy default, so a console
-- never shows full rights on a row that has none.
UPDATE checks SET execution_mode = 'sandboxed' WHERE type <> 'script' AND execution_mode <> 'sandboxed';
UPDATE jobs SET execution_mode = 'sandboxed' WHERE type <> 'run_script' AND execution_mode <> 'sandboxed';
