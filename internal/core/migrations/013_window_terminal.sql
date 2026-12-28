-- Which terminal holds the window ("tmux" or "rex").
ALTER TABLE windows ADD COLUMN terminal TEXT NOT NULL DEFAULT 'tmux' CHECK (terminal IN ('tmux', 'rex'));
