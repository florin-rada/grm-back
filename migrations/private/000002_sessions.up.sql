-- Session table for github.com/wader/gormstore/v2 (used through
-- gin-contrib/sessions). Created here so the server never migrates: the store
-- is built with SkipCreateTable. Column types follow gorm's PostgreSQL mapping
-- of gormstore's gormSession struct (string, string, time.Time x3); the primary
-- key is the ID field, and expires_at is indexed as gormstore declares.
CREATE TABLE sessions (
  id         varchar(191) NOT NULL,
  data       text,
  created_at timestamptz NULL,
  updated_at timestamptz NULL,
  expires_at timestamptz NULL,
  PRIMARY KEY (id)
);

CREATE INDEX idx_sessions_expires_at ON sessions (expires_at);
