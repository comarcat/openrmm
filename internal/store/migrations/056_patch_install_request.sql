-- Associate each approved patch with its outstanding install attempt.
-- Older claims have no request ID and can still receive a legacy reply.
ALTER TABLE agent_patches ADD COLUMN install_request_id TEXT;
