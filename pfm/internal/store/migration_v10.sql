CREATE TABLE IF NOT EXISTS omp_sessions (
  id TEXT PRIMARY KEY,
  path TEXT NOT NULL,
  size INTEGER NOT NULL DEFAULT 0,
  mtime_ns INTEGER NOT NULL DEFAULT 0,
  device INTEGER NOT NULL DEFAULT 0,
  inode INTEGER NOT NULL DEFAULT 0,
  parsed_offset INTEGER NOT NULL DEFAULT 0,
  anchor TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  user_title INTEGER NOT NULL DEFAULT 0,
  directory TEXT NOT NULL DEFAULT '',
  parent_id TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  first_prompt TEXT NOT NULL DEFAULT '',
  prompt_count INTEGER NOT NULL DEFAULT 0,
  assistant_count INTEGER NOT NULL DEFAULT 0,
  tokens_input INTEGER NOT NULL DEFAULT 0,
  tokens_output INTEGER NOT NULL DEFAULT 0,
  tokens_cache_read INTEGER NOT NULL DEFAULT 0,
  tokens_cache_write INTEGER NOT NULL DEFAULT 0,
  cost_nano_usd INTEGER NOT NULL DEFAULT 0,
  time_created_ms INTEGER NOT NULL DEFAULT 0,
  time_updated_ms INTEGER NOT NULL DEFAULT 0,
  fault TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS omp_sessions_updated
  ON omp_sessions(time_updated_ms DESC);
