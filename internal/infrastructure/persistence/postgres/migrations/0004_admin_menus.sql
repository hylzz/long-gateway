-- 与管理写入使用同一授权锁，避免升级检查和账号降权并发。
SELECT pg_advisory_xact_lock(7264938102);

CREATE TABLE auth.menus (
    id uuid PRIMARY KEY,
    code varchar(64) NOT NULL UNIQUE,
    parent_id uuid REFERENCES auth.menus(id) ON DELETE RESTRICT,
    title varchar(128) NOT NULL CHECK (length(btrim(title)) > 0),
    route varchar(256),
    sort_order integer NOT NULL DEFAULT 0 CHECK (sort_order >= 0),
    hidden boolean NOT NULL DEFAULT false,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (parent_id IS DISTINCT FROM id)
);
CREATE INDEX menus_parent_sort_idx ON auth.menus(parent_id,sort_order,id);
CREATE TABLE auth.role_menus (
    role_id uuid NOT NULL REFERENCES auth.roles(id) ON DELETE CASCADE,
    menu_id uuid NOT NULL REFERENCES auth.menus(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(role_id,menu_id)
);
CREATE INDEX role_menus_menu_idx ON auth.role_menus(menu_id);

INSERT INTO auth.api_permissions (id,path,method,group_name,description) VALUES
('00000000-0000-4000-8000-000000000014','/admin/v1/menus','GET','菜单','查询完整菜单树'),
('00000000-0000-4000-8000-000000000015','/admin/v1/menus/:id','GET','菜单','查询菜单详情'),
('00000000-0000-4000-8000-000000000016','/admin/v1/menus','POST','菜单','创建菜单'),
('00000000-0000-4000-8000-000000000017','/admin/v1/menus/:id','PATCH','菜单','修改菜单'),
('00000000-0000-4000-8000-000000000018','/admin/v1/menus/:id','DELETE','菜单','删除菜单'),
('00000000-0000-4000-8000-000000000019','/admin/v1/roles/:id/menus','GET','菜单','查询角色菜单授权'),
('00000000-0000-4000-8000-000000000020','/admin/v1/roles/:id/menus','POST','菜单','替换角色直接菜单授权'),
('00000000-0000-4000-8000-000000000021','/admin/v1/menus/current','GET','菜单','查询当前账号导航');
INSERT INTO auth.role_permissions(role_id,permission_id)
SELECT r.id,p.id FROM auth.roles r CROSS JOIN auth.api_permissions p
WHERE r.is_builtin AND (
 (r.code='platform-admin' AND r.scope='platform' AND p.id >= '00000000-0000-4000-8000-000000000014'::uuid)
 OR (r.code IN ('tenant-admin','org-admin') AND r.scope IN ('tenant','org') AND p.id IN ('00000000-0000-4000-8000-000000000019','00000000-0000-4000-8000-000000000021'))
 OR (r.code='app-owner' AND r.scope='app' AND p.id='00000000-0000-4000-8000-000000000021'))
ON CONFLICT DO NOTHING;

-- 不静默扩大自定义角色权限；已有账号的升级必须保留一个拥有完整新目录的平台管理员。
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM auth.admin_users WHERE status='active' AND deleted_at IS NULL)
 AND NOT EXISTS (
   WITH RECURSIVE inherited AS (
     SELECT id AS role_id,id AS ancestor_id,parent_id FROM auth.roles WHERE scope='platform'
     UNION
     SELECT i.role_id,r.id,r.parent_id FROM inherited i JOIN auth.roles r ON r.id=i.parent_id AND r.scope='platform'
   )
   SELECT u.role_id FROM auth.admin_users u
   JOIN inherited i ON i.role_id=u.role_id
   JOIN auth.role_permissions rp ON rp.role_id=i.ancestor_id
   WHERE u.status='active' AND u.deleted_at IS NULL AND u.role_scope='platform'
   GROUP BY u.role_id
   HAVING count(DISTINCT rp.permission_id)=(SELECT count(*) FROM auth.api_permissions)
 ) THEN
   RAISE EXCEPTION 'menu migration requires an active full platform administrator; recover builtin platform-admin before migration';
 END IF;
END $$;

INSERT INTO auth.menus(id,code,title,route,sort_order) VALUES
('00000000-0000-4000-a000-000000000001','system','系统管理',NULL,100)
ON CONFLICT (code) DO NOTHING;
INSERT INTO auth.menus(id,code,parent_id,title,route,sort_order)
SELECT v.id::uuid,v.code,p.id,v.title,v.route,v.sort_order
FROM (VALUES
 ('00000000-0000-4000-a000-000000000002','admin-users','账号管理','/system/admin-users',10),
 ('00000000-0000-4000-a000-000000000003','roles','角色管理','/system/roles',20),
 ('00000000-0000-4000-a000-000000000004','menus','菜单管理','/system/menus',30)
) AS v(id,code,title,route,sort_order)
CROSS JOIN auth.menus p WHERE p.code='system'
ON CONFLICT (code) DO NOTHING;
INSERT INTO auth.role_menus(role_id,menu_id)
SELECT r.id,m.id FROM auth.roles r CROSS JOIN auth.menus m
WHERE r.is_builtin AND (
 (r.code='platform-admin' AND r.scope='platform')
 OR (r.code IN ('tenant-admin','org-admin') AND r.scope IN ('tenant','org') AND m.code IN ('system','admin-users','roles')))
ON CONFLICT DO NOTHING;
UPDATE meta.config_revision SET auth_version=auth_version+1,updated_at=now() WHERE id=1;
