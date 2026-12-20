CREATE SCHEMA IF NOT EXISTS audit;

CREATE TABLE audit.admin_events (
    id uuid PRIMARY KEY,
    request_id varchar(128) NOT NULL,
    actor_user_id uuid NOT NULL,
    actor_username varchar(64) NOT NULL,
    tenant_id uuid,
    org_id uuid,
    app_id uuid,
    action varchar(64) NOT NULL,
    resource_type varchar(64) NOT NULL,
    resource_id varchar(128) NOT NULL,
    before_safe jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(before_safe) = 'object' AND octet_length(before_safe::text) <= 32768),
    after_safe jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(after_safe) = 'object' AND octet_length(after_safe::text) <= 32768),
    occurred_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((org_id IS NULL AND app_id IS NULL) OR tenant_id IS NOT NULL)
);
CREATE INDEX admin_events_tenant_idx ON audit.admin_events (tenant_id, occurred_at, id);
CREATE INDEX admin_events_org_idx ON audit.admin_events (tenant_id, org_id, occurred_at, id);
CREATE INDEX admin_events_actor_idx ON audit.admin_events (actor_user_id, occurred_at, id);
CREATE INDEX admin_events_time_idx ON audit.admin_events (occurred_at, id);
