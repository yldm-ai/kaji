-- People whom the operator lets upload. The key itself is shown once and never stored.
CREATE TABLE uploaders (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  key_hash TEXT NOT NULL UNIQUE,
  created_at INTEGER NOT NULL
);

-- A page's content and title lie in R2 alone, so that nothing of them stays in the database's history. Times are in seconds.
CREATE TABLE pages (
  id TEXT PRIMARY KEY,
  uploader TEXT NOT NULL,
  -- new until the content is stored, then live; gone once it is to be deleted; removed when the operator took it down.
  state TEXT NOT NULL CHECK (state IN ('new', 'live', 'gone', 'removed')),
  -- 1 as long as R2 may hold the content.
  stored INTEGER NOT NULL,
  bytes INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  pass_salt TEXT,
  pass_hash TEXT,
  views INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);

CREATE INDEX pages_by_uploader ON pages (uploader);
CREATE INDEX pages_by_end ON pages (expires_at);
CREATE INDEX pages_to_erase ON pages (state) WHERE state != 'live';

-- A report outlives its page, or stopping to share would answer it.
CREATE TABLE reports (
  id INTEGER PRIMARY KEY,
  page TEXT NOT NULL,
  uploader TEXT NOT NULL,
  reason TEXT NOT NULL,
  details TEXT NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE INDEX reports_by_page ON reports (page);

-- Content that nobody may upload again.
CREATE TABLE blocked (
  sha256 TEXT PRIMARY KEY,
  created_at INTEGER NOT NULL
);

-- Counters for limits. A key with a visitor's address in it is a keyed hash.
CREATE TABLE counters (
  key TEXT PRIMARY KEY,
  count INTEGER NOT NULL,
  until INTEGER NOT NULL
);

CREATE INDEX counters_by_end ON counters (until);
