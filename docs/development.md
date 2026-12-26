# 后端本地开发与验收

## 启动

使用 `go.mod` 声明的 Go 版本或更新版本。当前已实现健康检查、管理员初始化、登录、在线 profile、登出、自动续签、改密，以及账号/角色/API 授权、菜单与角色导航管理；尚未实现完整 Tenant/Org/App CRUD 和模型代理。

不依赖数据库的最小启动方式：

```bash
go run ./cmd/gateway -c configs/config.example.yaml
curl http://127.0.0.1:8888/health
curl http://127.0.0.1:8888/v1/health
curl http://127.0.0.1:8888/admin/v1/ping
```

不启用数据库时，只有探针可用；登录返回 `503 admin_auth_unavailable`，profile 无凭证返回 `401 invalid_admin_token`，不会开放匿名业务访问。

使用本机共享 PostgreSQL / Redis：

```bash
# 先启动本机共享基础设施；仓库不维护它们的 Compose 配置。
make db-init
# 普通服务启动不创建表；必须先显式迁移。
make migrate
# 安全注入稳定的 JWT 密钥（至少 32 字节），勿写入仓库。
read -r -s -p 'JWT signing key: ' LGW_JWT_SIGNING_KEY; echo
export LGW_JWT_SIGNING_KEY
# 首次启动要求 12–72 字节密码，原样保留空白，不出现在命令行历史中。
read -r -s -p 'Initial admin password: ' LGW_ADMIN_BOOTSTRAP_PASSWORD; echo
export LGW_ADMIN_BOOTSTRAP_PASSWORD
make run
```

`make db-init` 只创建本项目的角色和数据库，仅用于本地开发，不应对生产数据库运行。`make migrate` 使用 `configs/config.yaml`；指定其他配置时使用 `go run ./cmd/admin -c <配置文件> -action migrate`。

### 显式迁移与初始化

- 首批 migration 建立 `meta.tenants`、`meta.orgs`、`auth.roles`、`auth.admin_users`、`meta.config_revision`，以及 `public.schema_migrations` 账本；`0002` 加入 `audit.admin_events`，`0003` 加入 `auth.api_permissions`、`auth.role_permissions` 和内置角色的初始授权；`0004` 加入 `auth.menus`、`auth.role_menus`、菜单 API 目录及首次导航种子。Org 此时只有身份字段，治理字段随相关任务增量加入；没有 PostgreSQL 会话表。
- 迁移使用应用内嵌、带版本与 SHA-256 校验和的 SQL；同一固定连接获取/释放 advisory lock。每个版本的 DDL 和成功记录同事务提交，失败回滚，重复执行不重复建表。
- 单次迁移上限 2 分钟，锁等待上限 5 秒，单语句上限 60 秒。失败时停止部署；检查连通性、权限、迁移账本和数据库状态后重试，不自动执行 down，也不能通过改写已执行脚本或账本校验和“修复”。
- 普通启动只检查迁移版本/校验和，再初始化种子管理员，完成后才监听 HTTP。数据库比二进制旧、新或脚本校验不符时拒绝启动。生产迁移角色和运行角色应分离；运行角色需要读账本及访问本切片业务表，不需要 DDL 权限。
- 默认种子名为 `admin`，可用 `LGW_ADMIN_BOOTSTRAP_USERNAME` 显式指定，部署后保持稳定。首次密码**只读取** `LGW_ADMIN_BOOTSTRAP_PASSWORD`，不读取 YAML 中的密码。使用 bcrypt，入口拒绝超过 72 字节的密码，不做截断。
- 并发初始化只创建一份平台角色和账号；已有账号不覆盖密码、角色、强制改密或禁用/删除状态，重启不再要求初始密码。初始化后可从部署配置中移除该密码。首次账号默认 `must_change_password=true`，仅能查询 profile、修改密码和退出；完成改密后重新登录。

### 认证接口

| 接口 | 当前行为 |
|---|---|
| `POST /admin/v1/auth/login` | JSON 包含 `username`、`password`；成功返回 `token`、`token_type=Bearer`、UTC `expires_at` |
| `GET /admin/v1/auth/profile` | 使用 `Authorization: Bearer <token>`；返回当前 `id/username/nickname/role_id/scope/tenant_id/org_id/must_change_password` |
| `POST /admin/v1/auth/logout` | Bearer 认证后删除当前 sid；成功 `204`，相同未过期 JWT 重复退出仍为 `204`，不要求 sid 存在 |
| `PUT /admin/v1/auth/password` | Bearer + JSON `old_password`、`new_password`；成功 `204`，所有旧会话立即因凭证版本不符失效，必须重新登录 |
| `/health`、`/v1/health`、`/admin/v1/ping` | 公开探针，不代表完整业务能力已交付 |

登录、改密请求体最多 4 KiB，用户名为 3–64 字符的小写 ASCII 标识；登录密码为 1–72 字节（新建密码为 12–72 字节）。登录与改密共享单实例密码计算上限，最多 16 个，满载返回 `429 admin_login_busy`。这只是单实例资源保护，不替代后续部署层登录频率限制。

JWT 固定 HS256，强制校验签名、issuer、audience、签发/过期时间和标识；不从 claims 获取当前角色或数据范围。默认 token 30 分钟、会话绝对期限 12 小时；距 token 到期不超过 5 分钟时，受保护请求自动续签。会话先写 Redis 后才返回 token，所有 profile 请求在线核对 Redis 与 PG 的账号、归属、凭证版本及 epoch，响应不缓存。

续签响应头为 `X-New-Token` 和 `X-New-Expires-At`（UTC RFC3339），CORS 两种放行策略均暴露这两个头。控制台收到续签头后替换凭证；并发请求复用同一代 JWT。上一代仅保留最多 30 秒宽限，且不能超过原 token 到期时间。新 token 截止不超过登录时固定的会话绝对期限，达到该期限必须重新登录；已经过期的 JWT 不允许续签。登录之外的请求不能补建丢失或已退出的 sid。退出与改密不触发续签。

改密的新密码必须为 12–72 字节且与旧密码不同，原样保留空白。PG 事务在授权锁内复查当前身份和凭证，原子写入新哈希、清除强制改密标记、推进凭证/授权版本并写入 `admin.password_changed` 审计事件。审计不含密码及哈希；审计写入失败则整个变更回滚。提交后尽力删除当前 Redis sid，即使清理失败也返回改密成功，其他会话及残留 sid 均因在线版本核对失效。

- 新旧密码不满足改密契约（含旧密码错误）：`400 invalid_request`。
- 强制改密账号访问白名单外的受保护入口：`403 password_change_required`。
- 用户名不存在、密码错误、账号禁用/删除、无效 JWT、会话缺失/过期：`401 invalid_admin_token`。
- Redis/PG 不可用、会话数据损坏、无法确认持久代际：`503 admin_auth_unavailable`，不降级为仅 JWT 验签。
- 账号属于一个部门，profile 返回的 `scope` 表示当前角色范围；管理接口另行执行当前 API 权限及数据范围检查，不能仅凭 profile 或前端菜单放行。

### 账号、角色与 API 授权接口

下列接口都要求在线 Bearer 认证且已完成首次改密：

| 接口 | 行为 |
|---|---|
| `GET /admin/v1/admin-users` | 按数据范围分页；可用 `tenant_id`、`org_id` 缩小范围 |
| `POST /admin/v1/admin-users` | 创建账号，输入 `username/password/role_id` 及可选 `nickname/tenant_id/org_id`；初始强制改密 |
| `GET /admin/v1/admin-users/:id` | 查看范围内账号，不返回凭证 |
| `PATCH /admin/v1/admin-users/:id` | 带 `version`，可改 `nickname/role_id/status` 或设置 `must_change_password=true` |
| `DELETE /admin/v1/admin-users/:id?version=N` | 软删除，用户名不复用 |
| `GET /admin/v1/roles`、`GET /admin/v1/roles/:id` | 查询角色；非平台只可见自身可委派的角色 |
| `POST /admin/v1/roles` | 平台创建角色，输入 `code/name/scope`，可选 `parent_id/delegatable/default_router` |
| `PATCH /admin/v1/roles/:id` | 平台带 `version` 修改 `name/parent_id/delegatable/default_router`；不允许改 code/scope |
| `DELETE /admin/v1/roles/:id?version=N` | 平台删除非内置且无账号/子角色引用的角色 |
| `GET /admin/v1/roles/:id/permissions` | 返回角色版本、直接授权与含继承的有效权限 ID |
| `POST /admin/v1/roles/:id/permissions` | 平台带 `version`、`permission_ids` 整组替换直接授权；`[]` 撤销全部直接授权 |
| `GET /admin/v1/apis` | 分页权限目录；非平台只可见自己拥有的权限 |

列表参数 `page` 默认 1、上限 1,000,000；`page_size` 默认 20、上限 100。返回 `items/total/page/page_size`。创建返回 `201`，删除返回 `204`，其他成功返回 `200`。JSON 请求体上限 16 KiB；拒绝未知字段、重复/未知查询参数、非规范 UUID。角色 PATCH 省略 `parent_id` 保持原值，显式 `null` 清除继承；`default_router=""` 清除导航提示。更新、删除和授权替换都要求最新资源版本。

- 平台在自身 API 权限内跨 Tenant；Tenant 管理员在本租户全部部门内操作，Org 管理员只限自身部门和子树。非平台只能委派 `delegatable=true`、不超出自身有效权限的角色；Org 不得委派 tenant/platform。账号用户名及 Tenant/Org 归属不可修改。App scope 账号没有本组管理能力，绑定 App 的资源授权随后续 App 功能实现。
- 角色由平台统一维护，只允许同 scope 继承；内置角色不可删除、变更继承/可委派性或替换 API 授权（可调整其菜单授权）。`platform-admin` 初始拥有全部 21 个权限；`tenant-admin`、`org-admin` 初始拥有账号管理和目录读取权限，不拥有角色写权限；`app-owner` 仅拥有当前导航读取权限。目录及内置授权由迁移维护，不能通过 API 任意创建权限路径。
- 每次操作从同一 PG 快照加载完整授权事实并构建只读 Casbin 策略，无跨请求策略缓存，也没有可独立写入的 `casbin_rule`。匹配精确的路由模板与 HTTP 方法，角色继承不扩大数据范围。变更提交后的新请求及其他实例直接读取新权限；加载失败返回 `503`，不回退旧策略。
- 写入在全局授权锁内重新检查当前身份、权限、范围和资源版本；锁定配置版本行防止会话代际并发变化。检查变更后仍有至少一个 active、未删除且拥有完整目录有效权限的平台账号；失败返回 `409`。资源变更、授权版本递增和安全审计同事务提交；审计失败全部回滚。
- 禁用、删除、角色调整或强制改密会递增账号凭证版本；重新启用不恢复旧 token。Redis 旧 sid 可留到 TTL 到期，但不能通过在线 PG 校验。昵称变更不使 token 失效。
- 输入错误为 `400 invalid_request`；无权限或显式越界为 `403 admin_permission_denied`；不透明 ID 不存在或超出范围为 `404 admin_resource_not_found`；重名、版本过期、引用及安全约束冲突为 `409 admin_resource_conflict`。

当前实现上限：1,024 个角色、256 个 API 权限、16,384 条直接授权；继承链最多 32 个角色；部门范围最多 32 层、10,000 节点。创建/授权超限拒绝写入，已有数据出现非法循环或加载超限时拒绝放行，不截断后授权。账号创建的密码计算并发上限为每实例 16；这是资源保护，不是生产登录限流。

### 菜单与角色导航

| 路由 | 行为 |
|---|---|
| `GET /admin/v1/menus` | 完整管理树，含隐藏节点；不分页，返回 `{items: [...]}` |
| `POST /admin/v1/menus` | 创建：`code/title/parent_id/route/sort_order/hidden`；code 不可修改 |
| `GET /admin/v1/menus/{id}` | 单节点详情 |
| `PATCH /admin/v1/menus/{id}` | 提交 `version` 及要变更的字段；parent_id/route 缺失保持原值，显式 null 清空 |
| `DELETE /admin/v1/menus/{id}?version=N` | 有子菜单返回 409；叶节点删除时级联清理角色菜单关联 |
| `GET /admin/v1/roles/{id}/menus` | 返回 role_id、version、direct_menu_ids、effective_menu_ids |
| `POST /admin/v1/roles/{id}/menus` | 用 `{version, menu_ids: [...]}` 整组替换直接菜单；显式 [] 清空，缺失/null/重复/未知 ID 拒绝 |
| `GET /admin/v1/menus/current` | 当前账号可见导航树；仍需该 API 的独立权限 |

- 菜单定义为全局资源。CRUD 和菜单分配仅限持有相应 API 权限的平台账号；角色修改仍检查目标有效 API 权限不超过操作者。Tenant/Org 只能读取可委派角色的菜单授权，不能修改；App 只能按权限读取自身导航。
- 一个账号只有一个角色，菜单集合沿同 scope 父角色链取并集。当前导航补齐未授权祖先，标记 `container_only=true` 且 `route=null`；隐藏节点移除整个导航子树，空容器不返回。子菜单授权不授予父节点路由或任何 API 权限。允许直接调用已有权限的隐藏页面 API。
- 兄弟节点按 sort_order、id 升序排列；叶节点 children 和空树 items 都为 []。整棵树最多 256 节点、32 层；角色菜单关联最多 16,384 条。非法父节点、循环和超深度拒绝，数据库已有坏图时返回 503，不截断返回。
- route 只接受站内绝对路径（最多 256 字节），不接受外部地址、`//`、反斜杠、控制字符、URL 编码、点路径段、查询参数或 fragment。分组节点 route 可为 null。
- 菜单修改与安全审计、auth_version 递增同事务完成。角色菜单与角色/API 修改共用角色 version；删除菜单时推进直接关联角色 version。菜单变化不使登录失效，提交后的新请求跨实例生效。
- 首次种子为“系统管理 → 账号管理、角色管理、菜单管理”，页面路径分别为 `/system/admin-users`、`/system/roles`、`/system/menus`；这只定义导航，不代表前端已交付。内置 platform-admin 分配全部默认菜单，tenant-admin/org-admin 分配系统分组与账号/角色页，app-owner 默认无菜单。首次迁移后不再补回已删除种子，不覆盖人工标题、路径或授权。
- 升级至 0004 前暂停管理流量，确保至少一个 active、未删除的平台账号使用内置 platform-admin（或有效继承它的角色）。若仅有自定义完整旧权限角色，先用升级前版本的账号管理 API 将一个有效平台账号改为内置 platform-admin，再登录确认并执行迁移。迁移不会静默扩权自定义角色；若升级后将没有完整管理员，则原子失败而不是留下不可管理状态。迁移成功后按需显式分配自定义角色的新 API 权限，并检查无权限前端页面的菜单展示。

### Redis 回退后的会话失效

Redis 恢复/故障转移可能使已删除的 sid 重新出现。**必须先停止所有实例的管理认证流量（含登录），再执行：**

```bash
go run ./cmd/admin -c configs/config.yaml -action invalidate-sessions
```

该命令推进 PG 的 `session_epoch`，不会扫描或清空 Redis。确认数据库更新成功、全部实例读取当前数据库后才恢复流量；更新失败则保持关闭。现有 JWT 即使在 Redis 中仍有会话也会被拒绝。该命令不负责自动控制入口网关，不能把普通进程重启或 Redis Ping 当成回退恢复门禁；自动故障转移的运维联动仍需后续交付验证。

## 路由组织

路由入口统一在 `internal/interfaces/http/router.go`，按探针、数据面 `/v1`、控制面 `/admin/v1` 及 `auth/admin-users/roles/apis/menus` 子组显式注册 HTTP 方法、路径、handler 和认证中间件。`internal/interfaces/http/admin/` 只处理请求，不再隐藏路由注册；新增管理接口还需同步权限目录迁移与路由契约测试。

`AuthHandler`、`UserHandler`、`RoleHandler`、`MenuHandler`、`APIHandler` 由 `HTTPModule` 注册到 Fx，通过 `RouterParams` 注入，router 不创建 handler。每条路由直接绑定资源 handler 的具名方法，例如 `UserHandler.Create`、`RoleHandler.SetMenus`、`MenuHandler.Update`。关闭数据库依赖时仍提供 handler，由用例返回不可用；缺少 handler provider 则属于装配错误，不在 router 中回退构造。

### 管理功能分层

账号、角色、API 授权与菜单管理的调用链为：

```text
router → 资源 Handler → UserService / RoleService / MenuService / PermissionCatalog
       → AuthorizationExecutor → AuthorizationTransactions.WithinTransaction
       → 读取事实 → Domain Authority 校验/生成候选状态 → AuthorizationStore 写入
       → 校验最后管理员 → 推进授权版本、写审计 → 提交
```

- **Interface**：解析路径、查询与 JSON，保留 PATCH 中未提供和显式 `null` 的区别，统一输出 HTTP 响应；不决定授权或业务状态。
- **Application**：按资源组织用例：`UserService` 负责账号，`RoleService` 负责角色与角色授权，`MenuService` 负责菜单与导航，`PermissionCatalog` 负责 API 权限目录查询，`AuthService` 负责认证、会话与改密。`AuthorizationExecutor` 只复用事务与授权一致性流程，不提供资源业务入口。各服务提供 `CreateUser`、`SetRoleMenus` 等具名用例，决定读写事务边界，编排读取、领域检查、保存、版本与审计。`Operation` 仅用于输入校验、权限键及审计，不作为 HTTP 或仓储的通用分发入口。
- **Domain**：维护角色委派、权限子集、身份归属、角色继承、内置资源保护、菜单关系与最后可用平台管理员等规则。领域产生账号数据范围，由 SQL 在读取时落实，不能先全量读取再过滤。
- **Infrastructure**：实现事务和存储端口，执行 SQL、授权锁、条件版本更新、提交与回滚；不决定业务授权。仍使用 `pgx/v5 + pgxpool`，本次分层不改变数据库结构或 API 契约。

### 身份与技术模块分层

登录、续签、初始化、改密及恢复同样经 Application 用例执行。`Session` 与身份领域规则决定状态是否合法，Application 编排 PG/Redis/密码端口；初始化与改密不在 PG 仓储内执行业务流程。角色继承由领域 `PolicySnapshot` 校验，Casbin 只负责匹配；部门遍历由 PG 有界读取后交给领域校验完整性。

路由为认证入口显式指定用例类别（身份、改密、管理）。首次改密准入在领域判断，中间件不靠比较路径维护业务白名单。改密使用不续签的认证流程，避免返回刚被失效的凭证。

配置加载、DDL 迁移、日志、连接池、CORS 和 HTTP 生命周期仍分别保留在技术适配器/装配层，不添加空的领域服务。全项目逐项职责与一致性责任见[分层说明](architecture/layering.md)。

## 配置约定

- 文件选择优先级：`-c` > `LGW_CONFIG` > `configs/config.yaml`。
- 配置值优先级：`LGW_*` 环境变量 > YAML。配置键中的点和连字符替换为下划线，例如 `postgres.password` → `LGW_POSTGRES_PASSWORD`、`system.use-redis` → `LGW_SYSTEM_USE_REDIS`。
- 空环境变量会覆盖 YAML 值。白名单等复杂对象集合放在 YAML 中维护。
- `.env.example` 是变量模板，程序不自动读取 `.env`；可复制后由 shell 或部署平台导入。
- `system.addr` 必须能解析为 host:port（允许 `:8888` 这种空 host），HTTP 超时不得为负数，CORS 模式必须是已支持的值。
- YAML 中的 JWT 密钥为空，启用 PostgreSQL + Redis 后必须安全注入有效值；本地 PostgreSQL 示例密码不能用于生产。
- `jwt.expires-time`、`jwt.session-time` 和 `jwt.buffer-time` 使用 Go duration 字符串（如 `30m`、`12h`、`1800s`），解析后必须是整秒。expires-time 至少 1 秒，session-time 不能短于 expires-time；buffer-time 未设置时默认 5 分钟，且必须小于 token 有效期。

## 热重载范围

**目前只热重载 `cors` 策略。** 每个请求读取一个只读快照；文件保存后，后续控制面请求使用新策略，进行中的请求不切换策略。

- 支持直接写文件和编辑器重命名替换文件。
- YAML 解析或配置校验失败时保留上一版策略，记录不含配置原文的错误提示；修复后继续重载。
- 环境变量仍优先，因此被环境变量覆盖的 CORS 字段不会随 YAML 改变。
- 监听器由 Fx 生命周期管理，停止时关闭并等待回调退出。
- 地址、HTTP 超时、日志、数据库、Redis、JWT 等配置需要重启，不会原地修改启动配置，也不自动重建连接池。

`allow-all` 会反射 Origin 并允许携带凭证，仅适合开发；生产控制面应使用明确白名单。

## 启停与错误契约

- Fx 显式初始化启用的 PostgreSQL 和 Redis，在 HTTP 开始监听前执行有界 Ping；依赖不可用会导致启动失败，关闭开关则不连接。
- HTTP 端口绑定失败会直接导致启动失败，不再由后台协程直接退出进程。
- 正常停止时先关闭 HTTP，再释放 Redis / PostgreSQL；HTTP 等待在途请求的时间不超过停止上下文和 10 秒中的较小值，超时后主动断开连接。
- 未匹配路由返回 `404 not_found`，方法不支持返回 `405 method_not_allowed`，严格 CORS 拒绝返回 `403 cors_origin_denied`。这些响应及 panic 返回统一的 `{ "error": ... }` 格式，`request_id` 与 `X-Request-Id` 一致，空 `details` 输出 `{}`。

## 验收命令

```bash
make test
go test -race ./...
go build ./...
make vet
git diff --check
```

自动测试覆盖文件选择、环境变量覆盖、错误配置拒绝、真实文件事件、CORS 策略切换与失败保留、监听器关闭、Fx 依赖启动验证、端口占用、HTTP 退出和错误响应。默认测试不要求连接本机共享数据库，真实基础设施连通性需要单独做启停验证。

### 真实 PostgreSQL + Redis 验收

`internal/integration` 的基础设施测试默认跳过。显式提供一个**可清空**且名字以 `lgw_test_` 开头的独立数据库；测试会删除并重建该库中的 `auth`、`meta`、`audit` 和迁移账本，绝不能指向业务库。Redis 只创建随机 sid 并在结束时删除对应键，不执行 `FLUSHDB`。

以下示例沿用本机开发容器与角色：

```bash
(
  set -e
  db="lgw_test_admin_$(date +%s)"
  docker exec postgres psql -U postgres -v ON_ERROR_STOP=1 \
    -c "CREATE DATABASE $db OWNER long_gateway"
  trap 'docker exec postgres psql -U postgres -c "DROP DATABASE IF EXISTS $db WITH (FORCE)"' EXIT
  export LGW_TEST_POSTGRES_DSN="postgres://long_gateway:long_gateway@127.0.0.1:5432/$db?sslmode=disable"
  export LGW_TEST_REDIS_ADDR=127.0.0.1:6379
  go test -race -count=1 -v ./internal/integration
)
```

Redis 需要认证时同时设置 `LGW_TEST_REDIS_PASSWORD`。该测试覆盖迁移失败回滚/并发/重复/校验和、初始化/重启不覆盖密码或复活账号、四 scope 归属约束、登录/profile、坏签名与过期、缺失/损坏会话、PG/Redis 失败、凭证版本及 epoch 失效，以及真实 Fx 启停。还覆盖两个服务实例并发续签、登出与续签竞争、旧 token 宽限、绝对期限、强制改密、并发改密、审计失败回滚及 Redis 清理失败后凭证失效。恢复测试通过写回已退出 sid 并推进 PG epoch 验证应用侧拒绝，不模拟 Redis 主从自动故障转移或生产入口门禁联动。

菜单集成测试还覆盖 CRUD、显式 null PATCH、无效父节点/循环、跨实例乐观并发、单角色同 scope 菜单继承、隐藏子树与 API 权限独立、App 导航、范围拒绝、禁用会话、叶节点删除推进角色版本、审计失败回滚、重复迁移保留人工修改及删除，以及旧 schema 升级的完整平台管理员检查。

账号/角色集成场景另覆盖 API 目录与实际路由一致性、乐观版本及引用冲突、Tenant/部门子树可见性、越权委派拒绝、同 scope 角色继承、跨实例撤权、审计失败后授权回滚、账号生命周期对旧 token 的影响，以及并发停用最后一个完整权限平台账号的保护。非法角色图、部门循环和策略存储不可用均拒绝访问；继承深度边界另有单元测试。上述测试不替代生产规模压测或自动故障转移演练。
