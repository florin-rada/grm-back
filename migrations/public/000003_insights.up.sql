CREATE TABLE insights (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  runner_id BIGINT UNSIGNED NOT NULL,
  type ENUM('idle','zombie','underutilized','high_failure_rate','cost_spike','sync_failure') NOT NULL,
  severity ENUM('info','warning','critical') NOT NULL,
  description VARCHAR(1000) NOT NULL, details JSON NOT NULL,
  detected_at DATETIME(3) NOT NULL, last_seen_at DATETIME(3) NOT NULL,
  resolved_at DATETIME(3) NULL, resolved_by BIGINT UNSIGNED NULL, resolution ENUM('auto','manual') NULL,
  open_key TINYINT AS (IF(resolved_at IS NULL, 1, NULL)) STORED,
  UNIQUE KEY uq_insights_open (runner_id, type, open_key),
  KEY ix_insights_runner_resolved (runner_id, resolved_at),
  CONSTRAINT fk_insights_runner FOREIGN KEY (runner_id) REFERENCES runners(id) ON DELETE CASCADE,
  CONSTRAINT fk_insights_resolved_by FOREIGN KEY (resolved_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
