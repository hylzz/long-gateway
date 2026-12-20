CREATE SCHEMA IF NOT EXISTS auth;
CREATE SCHEMA IF NOT EXISTS meta;

CREATE TABLE meta.tenants (
    id uuid PRIMARY KEY,
    name varchar(128) NOT NULL UNIQUE CHECK (length(btrim(name)) > 0),
    slug varchar(64) NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9_-]{0,63}$'),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0)
);
CREATE INDEX tenants_created_idx ON meta.tenants (created_at, id);

CREATE TABLE meta.orgs (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES meta.tenants(id) ON DELETE RESTRICT,
    parent_id uuid,
    name varchar(128) NOT NULL UNIQUE CHECK (length(btrim(name)) > 0),
    slug varchar(64) NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9_-]{0,63}$'),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (id, tenant_id),
    FOREIGN KEY (parent_id, tenant_id) REFERENCES meta.orgs(id, tenant_id) ON DELETE RESTRICT,
    CHECK (parent_id IS NULL OR parent_id <> id)
);
CREATE INDEX orgs_parent_idx ON meta.orgs (tenant_id, parent_id, id);
CREATE INDEX orgs_created_idx ON meta.orgs (tenant_id, created_at, id);

CREATE TABLE auth.roles (
    id uuid PRIMARY KEY,
    code varchar(64) NOT NULL UNIQUE CHECK (code ~ '^[a-z][a-z0-9_-]{0,63}$'),
    name varchar(128) NOT NULL CHECK (length(btrim(name)) > 0),
    scope text NOT NULL CHECK (scope IN ('platform', 'tenant', 'org', 'app')),
    parent_id uuid,
    delegatable boolean NOT NULL DEFAULT false,
    is_builtin boolean NOT NULL DEFAULT false,
    default_router varchar(128),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (id, scope),
    FOREIGN KEY (parent_id, scope) REFERENCES auth.roles(id, scope) ON DELETE RESTRICT,
    CHECK (parent_id IS NULL OR parent_id <> id),
    CHECK (scope <> 'platform' OR NOT delegatable)
);
CREATE INDEX roles_parent_idx ON auth.roles (parent_id);

CREATE TABLE auth.admin_users (
    id uuid PRIMARY KEY,
    username varchar(64) NOT NULL UNIQUE CHECK (username ~ '^[a-z0-9][a-z0-9_.-]{2,63}$'),
    password_hash text NOT NULL CHECK (length(password_hash) > 0),
    nickname varchar(128) NOT NULL DEFAULT '',
    role_id uuid NOT NULL,
    role_scope text NOT NULL,
    tenant_id uuid REFERENCES meta.tenants(id) ON DELETE RESTRICT,
    org_id uuid,
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    must_change_password boolean NOT NULL DEFAULT true,
    credential_version bigint NOT NULL DEFAULT 1 CHECK (credential_version > 0),
    deleted_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (id, org_id, tenant_id),
    FOREIGN KEY (role_id, role_scope) REFERENCES auth.roles(id, scope) ON DELETE RESTRICT,
    FOREIGN KEY (org_id, tenant_id) REFERENCES meta.orgs(id, tenant_id) ON DELETE RESTRICT,
    CHECK (
        (role_scope = 'platform' AND tenant_id IS NULL AND org_id IS NULL)
        OR (role_scope IN ('tenant', 'org', 'app') AND tenant_id IS NOT NULL AND org_id IS NOT NULL)
    ),
    CHECK (deleted_at IS NULL OR status = 'disabled')
);
CREATE INDEX admin_users_org_idx ON auth.admin_users (tenant_id, org_id, created_at, id);
CREATE INDEX admin_users_role_idx ON auth.admin_users (role_id);

CREATE TABLE meta.config_revision (
    id smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    auth_version bigint NOT NULL DEFAULT 0 CHECK (auth_version >= 0),
    data_version bigint NOT NULL DEFAULT 0 CHECK (data_version >= 0),
    session_epoch bigint NOT NULL DEFAULT 1 CHECK (session_epoch > 0),
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO meta.config_revision (id) VALUES (1);
