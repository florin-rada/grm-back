CREATE TABLE gitlab_credentials (
  user_id BIGINT UNSIGNED PRIMARY KEY,
  instance_url VARCHAR(255) NOT NULL DEFAULT '',
  oauth_access_token_enc VARBINARY(4096) NULL,
  oauth_refresh_token_enc VARBINARY(4096) NULL,
  oauth_expires_at DATETIME(3) NULL,
  pat_enc VARBINARY(4096) NULL,
  pat_instance_url VARCHAR(255) NULL,
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
