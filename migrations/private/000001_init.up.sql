-- Sets updated_at when an UPDATE changes the row and does not assign
-- updated_at itself (an "ON UPDATE CURRENT_TIMESTAMP" column). An
-- explicit updated_at, as in the OAuth compare-and-swap, is kept as written.
CREATE FUNCTION touch_updated_at() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.updated_at IS NOT DISTINCT FROM OLD.updated_at AND NEW IS DISTINCT FROM OLD THEN
    NEW.updated_at := statement_timestamp();
  END IF;
  RETURN NEW;
END;
$$;

CREATE TABLE gitlab_credentials (
  user_id bigint PRIMARY KEY,
  instance_url varchar(255) NOT NULL DEFAULT '',
  oauth_access_token_enc bytea NULL,
  oauth_refresh_token_enc bytea NULL,
  oauth_expires_at timestamptz(3) NULL,
  pat_enc bytea NULL,
  pat_instance_url varchar(255) NULL,
  updated_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TRIGGER trg_gitlab_credentials_updated_at BEFORE UPDATE ON gitlab_credentials
  FOR EACH ROW EXECUTE FUNCTION touch_updated_at();
