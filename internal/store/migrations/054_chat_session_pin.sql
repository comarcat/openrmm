-- Allow operators to pin AI chat conversations to the top of their sidebar.
-- pinned_at is NULL when unpinned; ordering by pinned_at DESC NULLS LAST keeps
-- the most recently pinned conversations first, followed by newest unpinned.
ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS pinned_at TIMESTAMPTZ;

-- title_custom marks a title its owner typed. The title text alone cannot tell
-- a conversation renamed to 'New chat' from one still carrying the placeholder,
-- and naming a conversation from a message must only replace the placeholder.
ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS title_custom BOOLEAN NOT NULL DEFAULT false;
