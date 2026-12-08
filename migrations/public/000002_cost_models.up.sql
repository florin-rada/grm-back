-- scope_key is computed by the application (costmodel.CostModel.ComputeScopeKey),
-- not a stored generated column: MySQL 8 rejects CASCADE/SET NULL foreign keys on
-- base columns of a stored generated column.
CREATE TABLE cost_models (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  type ENUM('per_runner','per_tag','per_team','global') NOT NULL,
  team_id BIGINT UNSIGNED NULL, runner_id BIGINT UNSIGNED NULL, tag VARCHAR(255) NULL,
  rate DECIMAL(18,6) NOT NULL, currency CHAR(3) NOT NULL,
  created_by BIGINT UNSIGNED NOT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  scope_key VARCHAR(400) COLLATE utf8mb4_bin NOT NULL,
  UNIQUE KEY uq_cost_models_scope (scope_key), KEY ix_cost_models_team (team_id), KEY ix_cost_models_runner (runner_id),
  CONSTRAINT ck_cost_models_rate CHECK (rate >= 0),
  CONSTRAINT fk_cm_team FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE,
  CONSTRAINT fk_cm_runner FOREIGN KEY (runner_id) REFERENCES runners(id) ON DELETE CASCADE,
  CONSTRAINT fk_cm_created_by FOREIGN KEY (created_by) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
