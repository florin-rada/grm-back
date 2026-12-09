-- Session table for github.com/wader/gormstore/v2 (used through
-- gin-contrib/sessions). Created here so the server never migrates: the store
-- is built with SkipCreateTable. Column types follow gorm's MySQL mapping of
-- gormstore's gormSession struct.
CREATE TABLE sessions (
  id         VARCHAR(191) NOT NULL,
  data       LONGTEXT,
  created_at DATETIME(3) NULL,
  updated_at DATETIME(3) NULL,
  expires_at DATETIME(3) NULL,
  PRIMARY KEY (id),
  KEY idx_sessions_expires_at (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
