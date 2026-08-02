Status: ready-for-agent

# Spec: 账号与权限（Admin RBAC + 租户隔离）

## Problem Statement

long-gateway 的控制面（Admin API）需要一个能区分"谁是管理员、能管哪个租户"的账号权限体系，让平台管理员、Org 管理员、App 负责人各自只能在自己的权限范围内操作。
这是项目权限控制的基础，数据面的 Key 鉴权独立于本 spec，但控制面所有资源的 CRUD 都依赖本 spec 提供的认证与授权能力。

## Solution

基于 Casbin RBAC 实现控制面鉴权，账号体系按标准账号管理（用户/角色/权限）实现，并强制 Org 租户隔离：所有 Admin 请求经 JWT 认证 + Casbin 授权 + Org 隔离三道关卡。
账号模型参考 gin-vue-admin 的 SysUser/SysAuthority/SysApi，但按 DDD 四层落地，且替换 gva 的部门数据范围为 Org 租户隔离。

## User Stories

### 账号管理

1. 作为平台管理员，我想创建管理员账号（用户名/密码），以便分配给运维和 Org 管理员
2. 作为平台管理员，我想查看/禁用/删除管理员账号，以便管理账号生命周期
3. 作为管理员，我想用用户名+密码登录换取 JWT token，以便后续请求鉴权
4. 作为管理员，我想在 token 临近过期时自动续签，以便不打断操作
5. 作为管理员，我想登出使当前 token 失效（黑名单），以便防止 token 泄露后被利用
6. 作为管理员，我想修改自己的密码，以便定期更换
7. 作为平台管理员，我想强制某账号下次登录改密，以便初始化分发账号时安全
8. 作为管理员，我想查看自己的 profile，以便确认当前身份与所属 Org
9. 作为管理员，登录失败时返回统一的 401 invalid_admin_token，以便不泄露"用户名是否存在"

### 角色管理

10. 作为平台管理员，我想创建角色并分配给账号，以便按角色批量授权
11. 作为平台管理员，我想查看/编辑/删除角色，以便管理角色生命周期
12. 作为平台管理员，我想为角色分配 API 权限（path + method），以便控制角色能调用哪些接口
13. 作为平台管理员，我想为角色分配菜单权限，以便控制控制台侧边栏可见菜单（控制台读取菜单接口）
14. 作为平台管理员，我想支持角色树（父子角色），以便表达角色继承关系
15. 作为平台管理员，删除被账号引用的角色时返回 409 conflict，以便避免账号失去角色

### 权限管理

16. 作为平台管理员，我想查看所有 API 权限单元列表（path/method/group），以便知道可分配的权限
17. 作为平台管理员，我想按角色查看其拥有的 API 权限，以便审计
18. 作为平台管理员，我想更新角色的 API 权限集，以便调整角色能力
19. 作为系统，未授权的请求应返回 403，以便拒绝越权调用
20. 作为系统，Casbin 策略变更后应即时生效（无需重启），以便权限调整实时反映

### 租户隔离

21. 作为平台管理员，我想能跨 Org 操作（平台级角色），以便全局运维
22. 作为 Org 管理员，我想只能看到和操作自己所属 Org 的资源，以便租户间数据隔离
23. 作为 Org 管理员，我想创建本 Org 内的子账号并分配 Org 管理员/ App 负责人角色，以便分权管理
24. 作为系统，所有 Admin 资源查询必须带 org_id 过滤（平台级资源除外），以便从数据层防止跨租户读取
25. 作为系统，Org 管理员调用 `/admin/v1/orgs/{other_org_id}/apps` 应返回 403，以便防止越权访问其它租户
26. 作为 App 负责人，我想只能查看和管理自己负责的 App，以便细粒度分权

### 初始化与种子

27. 作为运维，我想首次启动时按需创建账号权限相关集合的索引，以便查询性能
28. 作为运维，我想首次启动时自动种子一个平台管理员账号和默认角色，以便初始化后立即可登录
29. 作为运维，我想种子账号密码可通过环境变量配置，以便生产环境强制修改默认密码
30. 作为运维，我想种子数据只在首次启动写入（幂等），以便重启不重复插入

## Implementation Decisions

### DDD 四层落位

- **Domain 层** `internal/domain/admin/`：聚合根 `AdminUser`、`Role`、`Org`（Org 聚合在本 spec 只定义身份相关字段，完整 Org CRUD 见 PRD 功能 spec）；值对象 `Permission`（path+method）；Repository 接口 `AdminUserRepository`、`RoleRepository`；领域服务 `AccessPolicy`（判定账号在 Org 内的角色）
- **Application 层** `internal/application/admin/`：用例 `LoginCommand`、`CreateAdminUserCommand`、`AssignRoleCommand`、`UpdateRolePermissionsCommand` 等；`AdminAppService` 编排
- **Interface 层** `internal/interfaces/http/admin/`：handler、DTO、router 注册到 `/admin/v1/auth`、`/admin/v1/admin-users`、`/admin/v1/roles`、`/admin/v1/menus`；中间件 `JWTAuth`、`CasbinAuth`、`OrgScope`
- **Infrastructure 层** `internal/infrastructure/`：`persistence/mongo/admin_user_repo.go`、`role_repo.go`；`auth/jwt.go`（HS256 + 续签 + 黑名单）；`auth/casbin.go`（casbin-mongo-adapter 或自实现 Casbin adapter 基于 mongo + 同步缓存 enforcer）

### 账号模型（参考 gva SysUser，按 DDD 改造）

Domain 聚合根 `AdminUser` 字段：ID、Username、PasswordHash、NickName、RoleID、OrgID（平台管理员为空或特殊值）、Status（active/disabled）、MustChangePwd、CreatedAt/UpdatedAt/DeletedAt。
密码用 bcrypt 哈希；明文永不存储。
PO（持久化对象）在 Infrastructure 层定义，与 Domain 实体用 converter 转换。

### 角色模型（参考 gva SysAuthority）

Domain 聚合根 `Role` 字段：ID、Name、ParentID（树形）、OrgScope（platform / org / app 三级，决定可见数据范围）、DefaultRouter、Permissions（API 权限集）、Menus（菜单集）。
平台级角色 OrgScope=platform；Org 管理员角色 OrgScope=org；App 负责人角色 OrgScope=app。

### 权限模型（参考 gva SysApi + Casbin）

- `SysApi` 等价的 Domain 值对象：Path、Method、Group、Description
- Casbin model 用 RBAC + keyMatch2（照搬 gva 内联 model 字符串）：`r = sub, obj, act`，`m = r.sub == p.sub && keyMatch2(r.obj,p.obj) && r.act == p.act`
- Casbin sub 用 RoleID（不用用户ID），用户->角色映射用 `g = _, _`
- Adapter 用 mongo-adapter（自实现或社区 casbin mongo adapter），与业务 DB 共库（V1）
- Enforcer 单例 + 1 小时缓存 + `LoadPolicy()` 在策略变更后调用以即时生效

### JWT（参考 gva `utils/jwt.go`）

- HS256，签名密钥来自 `config/jwt.go`
- Claims：UUID、UserID、Username、RoleID、OrgID、OrgScope、BufferTime、MustChangePwd、RegisteredClaims
- 临近 BufferTime 自动续签（singleflight 防并发重复）
- 黑名单：DB 表 + 启动时加载到内存/Redis；登出加入黑名单
- token 从 header `Authorization: Bearer <token>` 或 `x-token` 取（兼容 gva 风格）

### 租户隔离机制

- **认证阶段**：JWT 解析出 OrgID、OrgScope
- **授权阶段**：Casbin 判定角色对 path/method 是否有权限
- **数据隔离阶段**：`OrgScope` 中间件把 OrgID 注入 context；Repository 实现层强制按 `org_id` 字段过滤（MongoDB 查询条件，平台级资源如全局 Upstream、LogicalModel 除外，仅平台角色可访问）
- 平台管理员（OrgScope=platform）不带 org_id 过滤
- App 负责人（OrgScope=app）额外带 `app_id IN (该负责人管理的 app 列表)` 过滤

### 中间件链（控制面 `/admin/v1/*`）

```
RequestMeta -> Recovery -> AccessLog -> CORS
  -> JWTAuth（解析 token，拒绝 401 invalid_admin_token）
  -> MustChangePwdGuard（强制改密路由放行，其余拒绝）
  -> CasbinAuth（RBAC 判定，拒绝 403）
  -> OrgScope（注入 org_id/org_scope 到 context）
  -> handler
```

### 种子数据（参考 gva source/system）

- 首次启动按需创建集合索引（username 唯一、role_id、org_id 等），不使用 AutoMigrate
- 种子：平台管理员角色（OrgScope=platform，全部 API 权限）、Org 管理员角色、App 负责人角色
- 种子：平台管理员账号，用户名/密码来自环境变量 `LGW_BOOTSTRAP_ADMIN_USER` / `LGW_BOOTSTRAP_ADMIN_PASSWORD`（默认 `admin` / 随机生成并打印到日志一次）
- 种子：默认菜单树（控制台用）
- 幂等：插入前检查是否已存在

### 接口清单（主要）

- `POST /admin/v1/auth/login` - 登录返回 token
- `POST /admin/v1/auth/logout` - 登出
- `GET /admin/v1/auth/profile` - 当前账号信息
- `PUT /admin/v1/auth/password` - 修改密码
- `GET/POST/PATCH/DELETE /admin/v1/admin-users` - 账号 CRUD
- `GET/POST/PATCH/DELETE /admin/v1/roles` - 角色 CRUD
- `GET/POST /admin/v1/roles/{id}/permissions` - 角色权限分配
- `GET/POST/PATCH/DELETE /admin/v1/menus` - 菜单 CRUD
- `GET /admin/v1/apis` - API 权限单元列表（供分配）

### 不照搬 gva 的部分

- 不用 `global.GVA_*` 全局单例，改为构造函数注入
- 不用 gva 的 Department/Position 模型，Org 隔离替代部门数据范围
- 不用 gva 的 `DataScope` 回调，改为 Repository 层显式按 `org_id` 字段过滤（MongoDB query filter）

## Testing Decisions

### 测试 seam：控制面 Admin API HTTP 端到端

以 AdminUser + Org 资源访问为载体，验证认证、授权、租户隔离全链路。只测外部行为。

**好测试的标准**：
- 用种子平台管理员登录获取 token，`GET /admin/v1/auth/profile` 返回自身信息
- 无 token 调用受保护接口返回 401 invalid_admin_token
- 有效 token 但无权限的接口返回 403
- 平台管理员可访问跨 Org 资源
- 创建 OrgA 管理员 + OrgB 管理员，OrgA 管理员调用 `/admin/v1/orgs/{orgB_id}/apps` 返回 403
- OrgA 管理员调用 `/admin/v1/orgs/{orgA_id}/apps` 只返回 OrgA 的 App（不返回 OrgB 数据）
- 角色权限更新后，不重启服务，该角色账号的权限立即变化
- 登出后用旧 token 调用返回 401
- 临近过期 token 自动续签（响应头返回新 token）

**被测模块**：`internal/interfaces/http/admin/`、`internal/application/admin/`、`internal/domain/admin/`、`internal/infrastructure/auth/`、`internal/infrastructure/persistence/mongo/`

**测试 prior art**：项目无既有测试；gva 无端到端权限测试。可用 `httptest` 启动真实 router + 测试 MongoDB（testcontainers 或内存 mongo mock）+ 内存 Casbin enforcer。

### 测试数据库

- 优先用 testcontainers 起 MongoDB 真实测试
- 或用 mongo-memory-server 类似的内存 MongoDB
- 种子数据在测试 setup 中灌入

## Out of Scope

- 数据面 API Key 鉴权（Bearer sk-...）- 见 PRD 功能 spec
- Org/App/Key/Upstream/LogicalModel 的完整 CRUD - 见 PRD 功能 spec（本 spec 只提供账号权限基础，Org 资源作为隔离测试载体，最小 CRUD 即可）
- OAuth/OIDC/SSO 接入
- mTLS
- 控制台前端实现（本 spec 只提供菜单/权限 API 供前端消费）
- 操作审计日志入库（PRD F-O03 的审计是数据面为主，控制面操作记录可后续补）
- 多点登录策略配置（V1 默认允许多点登录）

## Further Notes

- 本 spec 依赖项目骨架 spec 就位（HTTP server、配置、DB、Redis、路由分组、中间件链）
- gin-vue-admin 探索报告见 [探索 agent](7eae9958-309a-4ad0-95e2-63f4ee4bbbb3)，含 JWT/Casbin/用户角色模型可参考文件清单
- ADR 建议：ADR-0002 控制面鉴权选型（JWT + Casbin RBAC + Org 租户隔离）
- 本 spec 与 PRD 功能 spec 可并行开发（前者管控制面身份，后者管数据面代理与业务聚合）
- PRD 开放问题 §11.1（Admin 鉴权采用静态 token/OIDC/mTLS）本 spec 采取 JWT 方案，后续若改 OIDC 仅需替换 JWT 实现
