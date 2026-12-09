CREATE TABLE users (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  email VARCHAR(320) NOT NULL,
  username VARCHAR(255) NOT NULL,
  full_name VARCHAR(255) NOT NULL DEFAULT '',
  is_admin BOOLEAN NOT NULL DEFAULT FALSE,
  keycloak_sub VARCHAR(64) NULL,
  gitlab_user_id BIGINT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uq_users_email (email),
  UNIQUE KEY uq_users_keycloak_sub (keycloak_sub),
  UNIQUE KEY uq_users_gitlab_user_id (gitlab_user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE teams (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  name VARCHAR(100) NOT NULL,
  description VARCHAR(1000) NOT NULL DEFAULT '',
  owner_id BIGINT UNSIGNED NOT NULL,
  is_personal BOOLEAN NOT NULL DEFAULT FALSE,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uq_teams_owner_name (owner_id, name),
  CONSTRAINT fk_teams_owner FOREIGN KEY (owner_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE team_members (
  team_id BIGINT UNSIGNED NOT NULL,
  user_id BIGINT UNSIGNED NOT NULL,
  role ENUM('owner','admin','member') NOT NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (team_id, user_id),
  KEY ix_team_members_user (user_id),
  CONSTRAINT fk_tm_team FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE,
  CONSTRAINT fk_tm_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE runners (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  instance_url VARCHAR(255) NOT NULL,
  gitlab_runner_id BIGINT NOT NULL,
  description VARCHAR(1000) NOT NULL DEFAULT '',
  active BOOLEAN NOT NULL DEFAULT FALSE,
  paused BOOLEAN NOT NULL DEFAULT FALSE,
  online BOOLEAN NOT NULL DEFAULT FALSE,
  status VARCHAR(32) NOT NULL DEFAULT '',
  runner_type VARCHAR(32) NOT NULL DEFAULT '',
  run_untagged BOOLEAN NOT NULL DEFAULT FALSE,
  gitlab_is_shared BOOLEAN NOT NULL DEFAULT FALSE,
  platform VARCHAR(64) NOT NULL DEFAULT '',
  locked BOOLEAN NOT NULL DEFAULT FALSE,
  maximum_timeout BIGINT NOT NULL DEFAULT 0,
  contacted_at DATETIME(3) NULL,
  max_concurrent BIGINT NOT NULL DEFAULT 0,
  sync_active BOOLEAN NOT NULL DEFAULT TRUE,
  sync_user_id BIGINT UNSIGNED NULL,
  registered_by BIGINT UNSIGNED NOT NULL,
  last_job_id BIGINT NULL,
  last_synced_at DATETIME(3) NULL,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uq_runners_instance_gid (instance_url, gitlab_runner_id),
  CONSTRAINT fk_runners_sync_user FOREIGN KEY (sync_user_id) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_runners_registered_by FOREIGN KEY (registered_by) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE runner_tags (
  runner_id BIGINT UNSIGNED NOT NULL,
  tag VARCHAR(255) NOT NULL,
  PRIMARY KEY (runner_id, tag),
  KEY ix_runner_tags_tag (tag),
  CONSTRAINT fk_rt_runner FOREIGN KEY (runner_id) REFERENCES runners(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE team_runners (
  team_id BIGINT UNSIGNED NOT NULL,
  runner_id BIGINT UNSIGNED NOT NULL,
  is_shared BOOLEAN NOT NULL DEFAULT FALSE,
  assigned_by BIGINT UNSIGNED NOT NULL,
  assigned_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (team_id, runner_id),
  KEY ix_team_runners_runner (runner_id),
  CONSTRAINT fk_tr_team FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE,
  CONSTRAINT fk_tr_runner FOREIGN KEY (runner_id) REFERENCES runners(id) ON DELETE CASCADE,
  CONSTRAINT fk_tr_assigned_by FOREIGN KEY (assigned_by) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE projects (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  instance_url VARCHAR(255) NOT NULL,
  gitlab_project_id BIGINT NOT NULL,
  name VARCHAR(255) NOT NULL DEFAULT '',
  path_with_namespace VARCHAR(1000) NOT NULL DEFAULT '',
  web_url VARCHAR(1000) NOT NULL DEFAULT '',
  synced_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uq_projects_instance_gid (instance_url, gitlab_project_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE pipelines (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  instance_url VARCHAR(255) NOT NULL,
  gitlab_pipeline_id BIGINT NOT NULL,
  project_id BIGINT UNSIGNED NULL,
  iid BIGINT NOT NULL DEFAULT 0,
  ref VARCHAR(255) NOT NULL DEFAULT '',
  status VARCHAR(32) NOT NULL DEFAULT '',
  web_url VARCHAR(1000) NOT NULL DEFAULT '',
  -- created_at/updated_at are GitLab's values
  created_at DATETIME(3) NULL,
  updated_at DATETIME(3) NULL,
  synced_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uq_pipelines_instance_gid (instance_url, gitlab_pipeline_id),
  CONSTRAINT fk_pipelines_project FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE jobs (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  runner_id BIGINT UNSIGNED NOT NULL,
  gitlab_job_id BIGINT NOT NULL,
  project_id BIGINT UNSIGNED NULL,
  pipeline_id BIGINT UNSIGNED NULL,
  name VARCHAR(255) NOT NULL DEFAULT '',
  stage VARCHAR(255) NOT NULL DEFAULT '',
  status VARCHAR(32) NOT NULL DEFAULT '',
  branch VARCHAR(255) NOT NULL DEFAULT '',
  web_url VARCHAR(1000) NOT NULL DEFAULT '',
  -- created_at/started_at/finished_at are GitLab's values
  created_at DATETIME(3) NOT NULL,
  started_at DATETIME(3) NULL,
  finished_at DATETIME(3) NULL,
  duration DOUBLE NOT NULL DEFAULT 0,
  queued_duration DOUBLE NOT NULL DEFAULT 0,
  synced_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  UNIQUE KEY uq_jobs_runner_gid (runner_id, gitlab_job_id),
  KEY ix_jobs_runner_created (runner_id, created_at),
  KEY ix_jobs_project_created (project_id, created_at),
  KEY ix_jobs_pipeline (pipeline_id),
  KEY ix_jobs_status (status),
  CONSTRAINT fk_jobs_runner FOREIGN KEY (runner_id) REFERENCES runners(id) ON DELETE CASCADE,
  CONSTRAINT fk_jobs_project FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE SET NULL,
  CONSTRAINT fk_jobs_pipeline FOREIGN KEY (pipeline_id) REFERENCES pipelines(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE offers (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  name VARCHAR(100) NOT NULL,
  description VARCHAR(1000) NOT NULL DEFAULT '',
  max_runners INT NOT NULL CHECK (max_runners >= 0),
  -- base_price is in cents
  base_price INT NOT NULL DEFAULT 0 CHECK (base_price >= 0),
  currency CHAR(3) NOT NULL,
  max_sync_rate INT UNSIGNED NOT NULL DEFAULT 60,
  published BOOLEAN NOT NULL DEFAULT FALSE,
  is_default_offer BOOLEAN NOT NULL DEFAULT FALSE,
  default_key TINYINT AS (IF(is_default_offer, 1, NULL)) STORED,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  deleted_at DATETIME(3) NULL,
  UNIQUE KEY uq_offers_default (default_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE user_offers (
  user_id BIGINT UNSIGNED PRIMARY KEY,
  offer_id BIGINT UNSIGNED NOT NULL,
  CONSTRAINT fk_uo_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_uo_offer FOREIGN KEY (offer_id) REFERENCES offers(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE tracking_events (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  uuid CHAR(36) NOT NULL,
  action VARCHAR(32) NOT NULL,
  target VARCHAR(1000) NOT NULL DEFAULT '',
  referrer VARCHAR(1000) NOT NULL DEFAULT '',
  timestamp DATETIME(3) NOT NULL,
  KEY ix_tracking_events_uuid (uuid),
  KEY ix_tracking_events_ts (timestamp)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE tracking_visitors (
  uuid CHAR(36) PRIMARY KEY,
  ip VARCHAR(45) NOT NULL DEFAULT '',
  country VARCHAR(64) NOT NULL DEFAULT ''
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

INSERT INTO offers (name, description, max_runners, base_price, currency, max_sync_rate, published, is_default_offer)
VALUES ('Free Tier', 'Default offer', 5, 0, 'USD', 60, TRUE, TRUE);
