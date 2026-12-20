CREATE TABLE auth.api_permissions (
    id uuid PRIMARY KEY,
    path varchar(256) NOT NULL,
    method varchar(16) NOT NULL CHECK (method IN ('GET','POST','PUT','PATCH','DELETE')),
    group_name varchar(64) NOT NULL,
    description varchar(256) NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (path,method)
);
CREATE TABLE auth.role_permissions (
    role_id uuid NOT NULL REFERENCES auth.roles(id) ON DELETE CASCADE,
    permission_id uuid NOT NULL REFERENCES auth.api_permissions(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(role_id,permission_id)
);
CREATE INDEX role_permissions_permission_idx ON auth.role_permissions(permission_id);

INSERT INTO auth.api_permissions (id,path,method,group_name,description) VALUES
('00000000-0000-4000-8000-000000000001','/admin/v1/admin-users','GET','账号','查询可管理账号'),
('00000000-0000-4000-8000-000000000002','/admin/v1/admin-users/:id','GET','账号','查询账号详情'),
('00000000-0000-4000-8000-000000000003','/admin/v1/admin-users','POST','账号','创建账号'),
('00000000-0000-4000-8000-000000000004','/admin/v1/admin-users/:id','PATCH','账号','修改账号'),
('00000000-0000-4000-8000-000000000005','/admin/v1/admin-users/:id','DELETE','账号','软删除账号'),
('00000000-0000-4000-8000-000000000006','/admin/v1/roles','GET','角色','查询可用角色'),
('00000000-0000-4000-8000-000000000007','/admin/v1/roles/:id','GET','角色','查询角色详情'),
('00000000-0000-4000-8000-000000000008','/admin/v1/roles','POST','角色','创建角色'),
('00000000-0000-4000-8000-000000000009','/admin/v1/roles/:id','PATCH','角色','修改角色'),
('00000000-0000-4000-8000-000000000010','/admin/v1/roles/:id','DELETE','角色','删除角色'),
('00000000-0000-4000-8000-000000000011','/admin/v1/roles/:id/permissions','GET','角色','查询角色授权'),
('00000000-0000-4000-8000-000000000012','/admin/v1/roles/:id/permissions','POST','角色','替换角色直接授权'),
('00000000-0000-4000-8000-000000000013','/admin/v1/apis','GET','权限','查询 API 权限目录');

INSERT INTO auth.roles (id,code,name,scope,delegatable,is_builtin) VALUES
('00000000-0000-4000-9000-000000000001','platform-admin','平台管理员','platform',false,true),
('00000000-0000-4000-9000-000000000002','tenant-admin','租户管理员','tenant',true,true),
('00000000-0000-4000-9000-000000000003','org-admin','部门管理员','org',true,true),
('00000000-0000-4000-9000-000000000004','app-owner','应用负责人','app',true,true)
ON CONFLICT (code) DO NOTHING;

INSERT INTO auth.role_permissions (role_id,permission_id)
SELECT r.id,p.id FROM auth.roles r CROSS JOIN auth.api_permissions p
WHERE (r.code='platform-admin' AND r.is_builtin AND r.scope='platform')
 OR (r.code IN ('tenant-admin','org-admin') AND r.is_builtin AND r.scope IN ('tenant','org')
 AND p.id NOT IN ('00000000-0000-4000-8000-000000000008','00000000-0000-4000-8000-000000000009',
 '00000000-0000-4000-8000-000000000010','00000000-0000-4000-8000-000000000012'));
UPDATE meta.config_revision SET auth_version=auth_version+1,updated_at=now() WHERE id=1;
