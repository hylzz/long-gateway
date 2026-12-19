-- Apply against the shared local Postgres (database `postgres`, superuser).
-- Idempotent. CREATE DATABASE is handled by `make db-init` (cannot run inside a DO block).

DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'long_gateway') THEN
    CREATE ROLE long_gateway LOGIN PASSWORD 'long_gateway';
  END IF;
END
$$;
