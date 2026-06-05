-- Initial schema for the cull photo-curation service.

CREATE TABLE IF NOT EXISTS sources (
  id         INTEGER PRIMARY KEY,
  name       TEXT NOT NULL,
  root_path  TEXT NOT NULL UNIQUE,
  kind       TEXT NOT NULL DEFAULT 'inbox',
  enabled    INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS photos (
  id              INTEGER PRIMARY KEY,
  source_id       INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
  rel_path        TEXT NOT NULL,
  abs_path        TEXT NOT NULL,
  filename        TEXT NOT NULL,
  media_type      TEXT NOT NULL,
  ext             TEXT,
  size_bytes      INTEGER NOT NULL,
  dev             INTEGER,
  inode           INTEGER,
  content_hash    TEXT,
  mtime           INTEGER NOT NULL,
  width           INTEGER NOT NULL DEFAULT 0,
  height          INTEGER NOT NULL DEFAULT 0,
  orientation     INTEGER NOT NULL DEFAULT 1,
  shot_at         INTEGER,
  camera_model    TEXT,
  duration_ms     INTEGER NOT NULL DEFAULT 0,
  state           TEXT NOT NULL DEFAULT 'pending',
  rating          INTEGER NOT NULL DEFAULT 0,
  flag            TEXT,
  skipped_at      INTEGER,
  skip_count      INTEGER NOT NULL DEFAULT 0,
  thumb_status    TEXT NOT NULL DEFAULT 'queued',
  thumb_error     TEXT,
  phash           INTEGER,
  has_phash       INTEGER NOT NULL DEFAULT 0,
  similar_group_id INTEGER,
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL,
  UNIQUE(source_id, rel_path)
);

CREATE INDEX IF NOT EXISTS idx_photos_state      ON photos(state);
CREATE INDEX IF NOT EXISTS idx_photos_shot_at    ON photos(shot_at);
CREATE INDEX IF NOT EXISTS idx_photos_devino     ON photos(dev, inode);
CREATE INDEX IF NOT EXISTS idx_photos_hash       ON photos(content_hash);
CREATE INDEX IF NOT EXISTS idx_photos_group      ON photos(similar_group_id);
CREATE INDEX IF NOT EXISTS idx_photos_thumb      ON photos(thumb_status);

CREATE TABLE IF NOT EXISTS thumbnails (
  id         INTEGER PRIMARY KEY,
  photo_id   INTEGER NOT NULL REFERENCES photos(id) ON DELETE CASCADE,
  size       TEXT NOT NULL,
  width      INTEGER,
  height     INTEGER,
  cache_path TEXT NOT NULL,
  format     TEXT NOT NULL,
  bytes      INTEGER,
  created_at INTEGER NOT NULL,
  UNIQUE(photo_id, size)
);

CREATE TABLE IF NOT EXISTS exif (
  photo_id     INTEGER PRIMARY KEY REFERENCES photos(id) ON DELETE CASCADE,
  camera_make  TEXT,
  camera_model TEXT,
  lens         TEXT,
  iso          INTEGER,
  f_number     REAL,
  exposure     TEXT,
  focal_len    REAL,
  gps_lat      REAL,
  gps_lon      REAL,
  raw_json     TEXT
);

CREATE TABLE IF NOT EXISTS actions (
  id         INTEGER PRIMARY KEY,
  photo_id   INTEGER NOT NULL REFERENCES photos(id) ON DELETE CASCADE,
  action     TEXT NOT NULL,
  from_path  TEXT,
  to_path    TEXT,
  prev_state TEXT,
  new_state  TEXT,
  batch_id   TEXT,
  undone     INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_actions_batch ON actions(batch_id);
CREATE INDEX IF NOT EXISTS idx_actions_photo ON actions(photo_id);

CREATE TABLE IF NOT EXISTS settings (
  key   TEXT PRIMARY KEY,
  value TEXT
);
