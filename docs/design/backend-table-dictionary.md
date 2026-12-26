# V1 候选表结构字典

状态：**设计基线；业务边界已确认。控制面身份/授权/菜单表已按 migration 落地，其余表仍是候选 schema。**
见 [ADR-0006](../adr/0006-tenant-hierarchy-and-redis-session.md)、[设计说明](tenant-and-session-revision.md)及[一致性契约](backend-consistency.md)。26 张 PostgreSQL 候选表按垂直功能增量落地；未落地部分的数值上限、索引和恢复步骤仍须实现验证。

当前认证与授权切片已通过显式 migration 实现 Tenant/Org 最小身份、role/user、API 目录及角色授权、config_revision、安全管理事件和迁移账本；不是本文 26 表全部落地，Org 治理字段尚未加入；菜单定义与角色菜单关联已落地。实际 SQL 见 [0001](../../internal/infrastructure/persistence/postgres/migrations/0001_admin_identity.sql)、[0002](../../internal/infrastructure/persistence/postgres/migrations/0002_admin_events.sql)、[0003](../../internal/infrastructure/persistence/postgres/migrations/0003_admin_permissions.sql) 与 [0004](../../internal/infrastructure/persistence/postgres/migrations/0004_admin_menus.sql)，接口、实现上限与真实集成验收见[开发文档](../development.md)。

## 1. 通用约定

- `PK` 为主键，`UQ` 为唯一约束，`FK` 为外键；未标 NULL 的字段均 NOT NULL。`—` 表示必须由应用显式提供，没有数据库默认值。
- 除 LogicalModel 的逻辑名、关联表复合键与单例表外，实体 ID 为应用生成的随机 UUID，数据库类型 `uuid`，对外作为不透明字符串。不要把调用方 `X-Request-Id` 转作主键。
- `created_at timestamptz` 默认事务当前时间；`updated_at timestamptz` 同默认，并由写入用例在成功更新时设置；没有隐式数据库触发器。API 输出 UTC ISO8601。
- 可变实体的 `version bigint` 默认 1，必须正数；更新以旧 version 条件写入并递增，避免丢失更新。单例发布版本有单独定义。
- 状态字段用 `text + CHECK`，不为每个状态新增 PostgreSQL enum。字符串上限同时在入口和 CHECK 中表达；只对有业务依据的标识做规范化，绝不 trim 密码、凭证或请求内容。
- 默认 FK `ON DELETE RESTRICT`。只有下面明确标记的纯关联删除可 CASCADE，不能级联删除用量或审计历史。
- 主键、唯一约束和表后列出的附加索引组成初版索引集；不笼统为所有字段建索引。跨行规则用事务、锁和 FK 保证，不将跨表逻辑塞进 CHECK。
- `jsonb` 默认 `'{}'` 的字段必须为对象；metadata 建议编码后不超过 16 KiB，管理事件安全快照不超过 32 KiB。限额为评审建议，业务实现时须一致落地。
- `auth`、`meta`、`meter`、`quota`、`audit` 为同库逻辑 schema。应用用显式 schema 名访问，迁移账户与运行账户权限分离。

PostgreSQL 的 CHECK 不支持持续验证其他行/表；复合外键必须引用主键/唯一约束。以下模型因此显式列出必要复合 UQ，而不是只在业务代码检查 Org 一致性。设计依据见文末官方资料。

## 2. 身份与授权（7 表）

### 2.1 `auth.roles`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK |
| code | varchar(64) / — | UQ；稳定角色标识，小写 ASCII；种子用固定 code，不以展示名判断权限 |
| name | varchar(128) / — | 非空展示名，可修改 |
| scope | text / — | `platform / tenant / org / app`；创建后不可修改 |
| parent_id | uuid NULL / NULL | 可选父角色；FK `(parent_id, scope) → roles(id, scope)`；不能等于自身 |
| delegatable | boolean / false | 是否允许租户内管理者在自身范围委派；platform 必须为 false，Org 管理员不可委派 tenant scope |
| is_builtin | boolean / false | 系统角色不能删除或改变安全语义；权限目录演进由显式迁移处理 |
| default_router | varchar(128) NULL / NULL | 控制台默认入口；只作导航提示，不授予 API 权限 |
| created_at, updated_at, version | 通用约定 | 乐观更新 |

约束/索引：`UQ(id, scope)`；`INDEX(parent_id)` 支持引用检查。删除存在账号引用或子角色引用的角色返回 409；纯 role_permissions/role_menus 可随未引用角色删除。变更父节点在授权全局写锁下检查整条祖先链，拒绝循环；仅从 `CHECK(parent_id != id)` 不能证明无环。

### 2.2 `auth.admin_users`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK |
| username | varchar(64) / — | 全局 UQ；建议小写 ASCII 登录标识，3–64 字符，删除后不复用 |
| password_hash | text / — | 成熟 bcrypt 编码；不存明文；入口处理其字节长度契约，不静默截断 |
| nickname | varchar(128) / `''` | 展示名，允许空 |
| role_id | uuid / — | 单角色；复合 FK `(role_id, role_scope) → roles(id, scope)` |
| role_scope | text / — | 受复合 FK 约束的角色 scope 副本，不是另一份可任意修改的权限 |
| tenant_id | uuid NULL / NULL | FK → meta.tenants；平台为空，其余账号必填 |
| org_id | uuid NULL / NULL | `(org_id,tenant_id)` FK → meta.orgs(id,tenant_id)；平台为空，其余账号必填且只有一个部门 |
| status | text / `'active'` | `active / disabled` |
| must_change_password | boolean / true | 仅允许已约定的 profile、改密与退出操作 |
| credential_version | bigint / 1 | 正数；改密、强制重置和账号安全失效操作递增 |
| deleted_at | timestamptz NULL / NULL | 软删除；非 NULL 时 status 必须 disabled |
| created_at, updated_at, version | 通用约定 | 更新角色/归属时同事务维护绑定、凭证/授权版本，Redis 会话不参与 PG 事务 |

约束/索引：`UQ(id,org_id,tenant_id)` 支撑 App 负责人复合 FK；`CHECK` 精确表达 platform 时两归属均为空、非平台时均非空，不能让 NULL 布尔结果放过非法组合。`INDEX(tenant_id,org_id,created_at,id)`、`INDEX(role_id)`。跨 Tenant 迁移身份禁止；V1 不开放同 Tenant 调部门接口。删除用户不级联删除审计，账号名不复用。

### 2.3 `auth.api_permissions`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK，稳定权限 ID |
| path | varchar(256) / — | 规范路由模板，如 `/admin/v1/apps/:app_id`，不是具体请求 URL |
| method | varchar(16) / — | 大写 HTTP method，允许列表校验，不使用隐含全方法通配 |
| group_name | varchar(64) / — | 权限展示分组 |
| description | varchar(256) / `''` | 中文用途说明 |
| created_at, updated_at | 通用约定 | 权限目录由版本化种子维护 |

约束：`UQ(path, method)`。不用菜单或调用方提交的任意 path 创建平台授权。V1 没有公开 API 权限目录删除接口；路由下线需迁移清理关联，默认新接口无授权即拒绝。

### 2.4 `auth.role_permissions`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| role_id | uuid / — | FK → roles，未引用角色删除时 CASCADE |
| permission_id | uuid / — | FK → api_permissions，RESTRICT |
| created_at | timestamptz / 当前时间 | 授予时间 |

约束：`PK(role_id, permission_id)`；`INDEX(permission_id)`。整组替换同事务提交并递增授权版本，不另建可独立写入的 casbin_rule。

### 2.5 `auth.menus`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK |
| code | varchar(64) / — | UQ，种子/授权使用的稳定标识 |
| parent_id | uuid NULL / NULL | FK → menus；父节点删除 RESTRICT |
| title | varchar(128) / — | 展示名 |
| route | varchar(256) NULL / NULL | 分组节点可空，仅限站内路由 |
| sort_order | integer / 0 | 非负，相同序号以 id 稳定排序 |
| hidden | boolean / false | 隐藏整个导航子树，不影响 API 权限或已授权页面的直接访问 |
| created_at, updated_at, version | 通用约定 | 层级修改需事务检查无环 |

约束/索引：不能引用自身；`INDEX(parent_id, sort_order, id)`。全局定义，仅平台按权限维护；最多 256 节点、32 层。可见子节点所需未授权祖先仅作为导航容器返回，route=null，不自动获得祖先路由或 API 权限。

### 2.6 `auth.role_menus`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| role_id | uuid / — | FK → roles，CASCADE |
| menu_id | uuid / — | FK → menus，CASCADE，仅删除导航关联 |
| created_at | timestamptz / 当前时间 | 授予时间 |

约束/索引：`PK(role_id, menu_id)`；`INDEX(menu_id)`。沿同 scope 角色祖先链取菜单并集，不能由此产生 API 授权。整组替换使用角色 version；删除菜单级联清理关联时推进直接关联角色 version。

### 2.7 `auth.app_owners`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| tenant_id, org_id | uuid / — | 所属 Tenant 与单一部门 |
| app_id | uuid / — | 复合 FK `(app_id,org_id,tenant_id) → meta.apps(id,org_id,tenant_id)` |
| user_id | uuid / — | 复合 FK `(user_id,org_id,tenant_id) → admin_users(id,org_id,tenant_id)` |
| created_at | timestamptz / 当前时间 | 绑定时间 |

约束/索引：`PK(app_id, user_id)`；`INDEX(user_id, app_id)`。复合 FK 阻止跨 Org 绑定；仅 `role_scope=app` 且同部门用户可成为负责人，由授权事务验证。账号从 app scope 改为其他 scope 时同事务删除其负责人绑定并失效旧会话；App 管理权限始终以实时 scope 判定，不能仅看此表是否有一行。

## 3. Meta 与接入配置（10 表）

### 3.1 `meta.tenants`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK；客户/企业的安全隔离标识 |
| name | varchar(128) / — | 非空展示名，全局 UQ，可修改 |
| slug | varchar(64) / — | 全局 UQ、小写 ASCII、创建后不可变且不复用（兼容工程基线） |
| status | text / `'active'` | `active / disabled`；disabled 阻断本 Tenant 全部新模型调用，不改写下级状态 |
| created_at, updated_at, version | 通用约定 | 租户级乐观更新 |

索引：`INDEX(created_at,id)`。V1 仅禁用，不提供业务删除；禁用与恢复、版本发布和管理审计同事务。Tenant slug/name 唯一为保守工程基线，不将候选字段宣称为已发布接口。


### 3.2 `meta.orgs`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK；身份与业务统一部门标识，不再充当 Tenant |
| tenant_id | uuid / — | FK → meta.tenants；创建后不可跨租户迁移 |
| parent_id | uuid NULL / NULL | `(parent_id,tenant_id)` FK → orgs(id,tenant_id)；NULL 为根，禁止自己为父；V1 创建后不可变，不开放部门重组接口 |
| name | varchar(128) / — | 全局 UQ，可修改；当前全局唯一范围 |
| slug | varchar(64) / — | 全局 UQ；小写 ASCII URL 标识，创建后不可变、不复用 |
| status | text / `'active'` | `active / disabled` |
| upstream_policy_mode | text / `'unrestricted'` | `unrestricted / allowlist`，与绑定条数分离 |
| metadata | jsonb / `'{}'` | 有界对象，不接受凭证 |
| created_at, updated_at, version | 通用约定 | 禁用不删除依赖对象或历史 |

约束/索引：`UQ(id,tenant_id)`；`INDEX(tenant_id,parent_id,id)` 支持部门树，`INDEX(tenant_id,created_at,id)` 支持租户列表。父节点变更在同 Tenant 结构锁下检查祖先链，禁止循环及跨租户父节点。初版不开放改父节点，创建时检查祖先链；第一批账号 migration 需统一 Tenant/Org 最小身份字段，不建 auth.orgs。

### 3.3 `meta.apps`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK |
| tenant_id | uuid / — | 所属 Tenant，不从未验证的请求参数取得 |
| org_id | uuid / — | `(org_id,tenant_id)` FK → orgs(id,tenant_id)；创建后不可迁移 |
| name | varchar(128) / — | 非空展示名，不要求 Org 内唯一 |
| slug | varchar(64) / — | Org 内唯一、创建后不可变、不复用 |
| status | text / `'active'` | `active / disabled` |
| upstream_policy_mode | text / `'unrestricted'` | `unrestricted / allowlist` |
| qps_limit | integer NULL / NULL | NULL 使用全局默认；0 明确拒绝所有请求；正数使用该 App 限额 |
| metadata | jsonb / `'{}'` | 有界对象 |
| created_at, updated_at, version | 通用约定 | 乐观更新 |

约束/索引：`UQ(org_id, slug)`、`UQ(id,org_id,tenant_id)`，`CHECK(qps_limit >= 0)`；`INDEX(tenant_id,org_id,created_at,id)`。禁用立即影响后续请求的在线身份校验，恢复启用不自动恢复已吊销 Key。

### 3.4 `meta.api_keys`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK |
| tenant_id, org_id, app_id | uuid / — | 复合 FK `(app_id,org_id,tenant_id) → apps(id,org_id,tenant_id)` |
| name | varchar(128) / — | 非空备注名，可重复 |
| token_hash | bytea / — | UQ；成熟哈希实现产生的固定 32 字节摘要；原 token 为高熵随机值，不是用户口令 |
| token_prefix | varchar(32) / — | 仅展示的短前缀，不作为完整认证因子 |
| status | text / `'active'` | `active / revoked`，吊销不可逆 |
| expires_at | timestamptz NULL / NULL | NULL 永不过期，否则晚于创建时间 |
| revoked_at | timestamptz NULL / NULL | 与 revoked 状态一致 |
| rotated_from_id | uuid NULL / NULL | 复合 FK `(rotated_from_id, app_id) → api_keys(id, app_id)` |
| created_at, updated_at, version | 通用约定 | 轮换旧、新 Key 同事务 |

约束/索引：`UQ(id, app_id)`；不能轮换自引用；`INDEX(tenant_id,org_id,app_id,created_at,id)`。禁止业务硬删 Key。默认轮换先锁旧 Key，避免同一个活跃 Key 被并发“吊销并轮换”多次；客户端重试不是返回原明文的通道。若响应丢失，重新创建或再轮换，不存可供重放的 Key 明文。

### 3.5 `meta.upstreams`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK |
| name | varchar(128) / — | 全局 UQ，便于配置导入引用 |
| type | text / — | `openai / deepseek / openai_compatible` |
| base_url | varchar(2048) / — | 经安全校验的 http(s) base URL，不带用户信息 |
| credential_ciphertext | bytea / — | 成熟 AEAD 实现的加密结果，不可为空 |
| credential_key_id | varchar(64) / — | 外部加密密钥版本标识，不是密钥本身 |
| credential_format | smallint / 1 | 正数，密文封装版本；nonce 等由加密组件定义，不自行设计算法 |
| credential_hint | varchar(32) / `''` | 可选安全展示提示，不保存完整凭证；默认空 |
| timeout_ms | integer / 60000 | 正数；建议最多 600000，流式空闲/总时长另行配置 |
| status | text / `'active'` | `active / disabled` |
| default_headers | jsonb / `'{}'` | 有界 string→string 对象；拒绝 Authorization/Cookie/Host/逐跳头及其他隐含凭证，敏感凭证走加密字段 |
| created_at, updated_at, version | 通用约定 | 缺失或错误外部密钥时失败，不降级明文 |

删除：逻辑模型主/备或出站绑定仍引用时 RESTRICT，API 返回 409 并说明需先解除引用；历史尝试没有此 FK，故历史不阻止无当前引用的删除。上游改名/删除后历史依靠 ID 与安全名称快照解释。

### 3.6 `meta.logical_models`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | varchar(128) / — | PK；大小写敏感的稳定逻辑名，创建后不可改且不复用 |
| display_name | varchar(128) / `''` | 可空内容展示名 |
| modality | text / — | `chat / embeddings`，创建后不可改变 |
| status | text / `'active'` | `active / disabled` |
| primary_upstream_id | uuid / — | FK → upstreams |
| primary_model | varchar(256) / — | 非空上游模型名，不规范化其大小写 |
| primary_timeout_ms | integer NULL / NULL | NULL 继承上游配置，否则正数且在上限内 |
| fallback_upstream_id | uuid NULL / NULL | FK → upstreams |
| fallback_model | varchar(256) NULL / NULL | 与 fallback_upstream_id 同时存在，存在时非空 |
| fallback_timeout_ms | integer NULL / NULL | 无 fallback 时必须 NULL，否则可空继承 |
| fallback_on_429 | boolean / false | 可选 429 切备开关，默认关闭 |
| token_weight | numeric(12,4) / 1.0000 | `0 < weight <= 1000`，拒绝超精度输入而非静默舍入 |
| created_at, updated_at, version | 通用约定 | 模型状态与引用更新同事务 |

索引：`INDEX(primary_upstream_id)`、`INDEX(fallback_upstream_id)`。允许同一上游上的不同实际模型作为主备；禁止主备的 `(upstream_id, upstream_model)` 完全相同。上游 active 检查用例在事务中锁定依赖；上游后来禁用时模型不可继续调用该上游，不依赖“创建时检查过”。

### 3.7 `meta.org_upstream_bindings`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| tenant_id, org_id | uuid / — | `(org_id,tenant_id)` FK → orgs(id,tenant_id)；仅直属 Org 生效 |
| upstream_id | uuid / — | FK → upstreams |
| created_at | timestamptz / 当前时间 | 绑定时间 |

约束/索引：`PK(org_id, upstream_id)`、`INDEX(upstream_id)`。仅 mode=allowlist 时生效；进入 unrestricted 时同事务清除旧绑定，不保留隐藏的旧策略。

### 3.8 `meta.app_upstream_bindings`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| tenant_id, org_id, app_id | uuid / — | 复合 FK `(app_id,org_id,tenant_id) → apps(id,org_id,tenant_id)` |
| upstream_id | uuid / — | FK → upstreams |
| created_at | timestamptz / 当前时间 | 绑定时间 |

约束/索引：`PK(app_id, upstream_id)`、`INDEX(upstream_id)`。App 扩大自身 allowlist 不能绕过直属 Org 交集；模式切换与绑定替换同事务完成。

对外白名单字段映射：`null` 对应 unrestricted 且无绑定；`[]` 对应 allowlist 且零绑定；非空列表对应 allowlist 及相应绑定。PATCH 字段缺失表示保持原样。两层均 unrestricted 时转平台默认策略，生产默认拒绝，开发仅通过显式配置放开；平台默认先使用启动配置，不为此增加业务表。Tenant 与所有祖先 Org 不参与白名单继承；启停状态仍检查 Tenant 与完整祖先链，不能混淆。

### 3.9 `meta.quota_policies`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK，长期稳定 |
| tenant_id, org_id | uuid / — | `(org_id,tenant_id)` FK → orgs(id,tenant_id)；Org/App 预算都保存所属 Tenant 与直属部门 |
| app_id | uuid NULL / NULL | NULL 是直属 Org 预算；非 NULL 通过 `(app_id,org_id,tenant_id)` FK → apps(id,org_id,tenant_id) |
| period | text / — | `day / month`，创建后不可变 |
| timezone | varchar(64) / `'UTC'` | 合法 IANA 时区，应用校验；修改只在下一个边界生效，见一致性文档 |
| timezone_activated_at | timestamptz NULL / NULL | 时区切换后记录生效点，首个过渡桶不得早于该点；从未切换时为空 |
| limit_tokens | bigint / — | `0 <= limit <= 10^12`；单位为计费 Token，0 禁止新增预算占用，不代表无限 |
| status | text / `'active'` | `active / disabled`；disabled 表示不再约束新请求，不删除旧桶/日志 |
| pending_timezone | varchar(64) NULL / NULL | 已确认在下个周期切换的目标时区 |
| timezone_effective_at | timestamptz NULL / NULL | 与 pending_timezone 同时存在，表示旧时区的下个边界 |
| created_at, updated_at, version | 通用约定 | 同周期调整额度不改变已发生用量 |

约束/索引：Org 用 `UQ(org_id, period) WHERE app_id IS NULL`；App 用 `UQ(app_id, period) WHERE app_id IS NOT NULL`；`UQ(id,org_id,tenant_id)` 用于预留项归属 FK；`INDEX(tenant_id,org_id,app_id)`。不能靠包含 NULL 的普通 UQ 保证“同 Org 同周期只有一条”。禁用后重启用同一策略不清空本周期历史；初次新增策略也要把本周期既有计费量纳入使用量。没有 Tenant 或祖先 Org 预算；Org 用量只统计本部门直属 App，不含子树。

### 3.10 `meta.config_revision`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | smallint / 1 | PK，CHECK id=1，单例 |
| auth_version | bigint / 0 | 非负；授权、负责人和身份范围变更时递增 |
| data_version | bigint / 0 | 非负；路由、Key、状态、白名单、QPS、配额变更时递增 |
| session_epoch | bigint / 1 | 正数；Redis 会话状态可能回退时在 PG 递增，旧 JWT/会话不能重用；工程方案见设计说明 |
| updated_at | timestamptz / 当前时间 | 与对应配置事务共同更新 |

无需额外索引。是持久化“有更新”的版本标记，不是通知消费日志。仅控制面更新，不在每个代理请求递增，避免不必要的全局热锁。

## 4. 调用与计量（3 表）

### 4.1 `meter.requests`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK；网关每次入站独立生成，持久幂等根 |
| request_id | varchar(128) / — | 外部关联标识，**不唯一**；客户端可重复传入 |
| tenant_id, org_id, app_id, key_id | uuid / — | 已验证身份的历史快照，不用实时资源 FK，更不允许级联删除 |
| tenant_slug, org_slug, app_slug | varchar(64) / — | 当时资源快照，资源禁用后仍可解释 |
| endpoint | text / — | `chat / embeddings`；models/探针不进入 LLM Token 账本 |
| logical_model | varchar(128) NULL / NULL | 经验证的逻辑名；无效模型时为空，不把任意输入当维度 |
| requested_model | varchar(128) NULL / NULL | 有界、安全的请求模型标识，未解析则空；不是请求全文 |
| model_version | bigint NULL / NULL | 对应配置快照版本 |
| token_weight | numeric(12,4) / 1.0000 | 请求期权重快照，非后台重读模型当前权重 |
| stream | boolean / false | 请求模式 |
| state | text / `'started'` | `started / completed / recovered_unknown` |
| started_at | timestamptz / — | 入站时间，Usage 时间归属 |
| budget_at | timestamptz / — | 数据库时钟的预算准备/判定时间；admitted 后固定，区别于 Usage 入站时间 |
| estimated_prompt_tokens | bigint / — | 单次尝试输入的保守估算，非负；恢复依据，不代表精确 usage |
| estimated_max_completion_tokens | bigint / — | 单次尝试最大输出估算，非负；Embeddings 为 0 |
| estimated_attempts | smallint / 1 | 当时允许的尝试数，IN(1,2)；无调用拒绝也使用合法默认，实际消费仍为 0 |
| estimated_billable_tokens | bigint / — | 最多允许尝试的总预留估算，非负；即使当时无策略也保存以恢复在途占用 |
| deadline_at | timestamptz / — | 有限最大生命周期，晚于 started_at |
| lease_expires_at | timestamptz / — | 执行租约，不得晚于 deadline_at 加恢复宽限 |
| completed_at | timestamptz NULL / NULL | completed/recovered_unknown 必填 |
| status_code | smallint NULL / NULL | 对外已提交的状态；有值时 100–599；中途断流可能仍为 200 |
| error_code | varchar(64) NULL / NULL | 逻辑失败独立记录，不能只看 HTTP 200 |
| fallback_used | boolean / false | 是否实际启动备用尝试 |
| version | bigint / 1 | 状态 CAS，防正常执行与恢复任务同时最终化 |

约束/索引：`UQ(id,tenant_id,org_id,app_id)` 支撑恢复日志的历史身份一致性；`INDEX(tenant_id,started_at,id)`、`INDEX(tenant_id,org_id,started_at,id)`、`INDEX(tenant_id,org_id,app_id,started_at,id)`、`INDEX(request_id,started_at)`；`INDEX(started_at,id)` 支持平台有界查询，`INDEX(tenant_id,org_id,budget_at,id)` 支持直属部门周期重建；未终态部分索引 `(lease_expires_at, id) WHERE state='started'`。当前身份与 Tenant/Org/App 归属、Tenant/祖先部门启停在请求写入前在线校验，历史 ID 不能反向从调用方字段构造。

### 4.2 `meter.upstream_attempts`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| request_pk | uuid / — | FK → requests，RESTRICT |
| attempt_no | smallint / — | 1 主、2 备；CHECK IN(1,2) |
| upstream_id | uuid / — | 当时上游 ID 快照，无资源 FK |
| upstream_name | varchar(128) / — | 安全名称快照 |
| upstream_model | varchar(256) / — | 实际模型名，不保存凭证/base_url 查询参数 |
| state | text / `'started'` | `started / completed / unknown` |
| started_at | timestamptz / — | 必须在发出外部调用前持久记录 |
| finished_at | timestamptz NULL / NULL | 完成或恢复时设置 |
| status_code | smallint NULL / NULL | 上游响应状态；无响应为空 |
| error_code | varchar(64) NULL / NULL | 固定分类 |
| prompt_tokens, completion_tokens, total_tokens | bigint NULL / NULL | 已知时均非负；unknown 不是 0 |
| usage_source | text / `'unknown'` | `upstream / estimated / none / unknown` |

约束/索引：`PK(request_pk, attempt_no)`，同一请求按 attempt_no 递增；Token 字段须同时为空或同时存在，total 与两分量一致。无附加索引，按请求主键读取。失败尝试确实已产生的 Token 也进入请求合计；仅无法证明是否发送时不能自动记零。

### 4.3 `meter.usage_records`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| request_pk | uuid / — | PK 且 FK → requests；一个入站一次最终计量 |
| prompt_tokens, completion_tokens, total_tokens | bigint / — | 非负；所有实际尝试合计；total=prompt+completion |
| billable_tokens | bigint / — | 非负，按请求权重快照向上取整；禁止 float 累加 |
| usage_source | text / — | `upstream / estimated / mixed / none / recovery_estimate` |
| measurement_status | text / `'final'` | `final / provisional`；恢复估算须 provisional，不伪装精确 usage |
| measured_at | timestamptz / — | 本次结果时间 |
| version | bigint / 1 | 同一结果重复写不递增；经批准的恢复修正才递增 |

与 requests 在同事务写终态；Usage/attempts 不重复保存 tenant_id，查询必须连接受范围约束的 requests 取租户、逻辑模型、入站时间与结果。confirmed no-call 的拒绝请求 Token=0/source=none；未知消耗使用保守恢复估算且暴露 provisional，不写“精确 0”。状态更正不能直接 SQL 加一笔计数，必须替换同一行并触发配额差额同步。

V1 不建 hourly/day 聚合表。请求量 `COUNT(usage_records.request_pk)`、错误量按 `error_code` 或非成功结果计算，流中错误不能漏掉；Usage 可增加 `estimated_request_count/provisional_request_count` 字段，作为评审建议同步接口规格。

## 5. 配额持久日志（3 表）

### 5.1 `quota.reservations`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| request_pk | uuid / — | PK；复合 FK `(request_pk,tenant_id,org_id,app_id)` → meter.requests(id,tenant_id,org_id,app_id) |
| tenant_id, org_id, app_id | uuid / — | 与 requests 复合 FK 约束的不可变历史身份快照；不挂实时资源 FK |
| phase | text / `'prepared'` | `prepared / reserved / finalized / rejected / cancelled` |
| admitted_at | timestamptz NULL / NULL | reserved 时持久确认，未确认不得发送上游 |
| expires_at | timestamptz / — | 请求最大生命周期加有限恢复宽限，不用于自动丢弃占用 |
| finalized_usage_version | bigint NULL / NULL | 已持久接收的 Usage 版本，finalized 时非空 |
| redis_synced_usage_version | bigint NULL / NULL | 已反映到 Redis 的 Usage 版本；允许暂时落后，不能据此抛弃账本 |
| cancelled_reason | varchar(64) NULL / NULL | 明确未开始调用、取消或治理拒绝的原因 |
| created_at, updated_at, version | 通用约定 | 持久状态与热状态不是同一事务 |

约束/索引：`UQ(request_pk,org_id,tenant_id)`；`INDEX(tenant_id,org_id,phase,created_at)`；待恢复部分索引 `(expires_at, request_pk)`。phase 转换用 CAS，非法回退拒绝。`prepared` 在恢复中保守保留占用，但能证明从未 admitted、无任何 attempt 的情况可安全撤销。

### 5.2 `quota.reservation_items`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| request_pk | uuid / — | 预留所属请求 |
| tenant_id, org_id | uuid / — | 复合 FK `(request_pk,org_id,tenant_id)` → reservations(request_pk,org_id,tenant_id) |
| policy_id | uuid / — | 复合 FK `(policy_id,org_id,tenant_id)` → meta.quota_policies(id,org_id,tenant_id) |
| period_start, period_end | timestamptz / — | 固定桶边界，end > start；结算不能换到完成时所在周期 |
| timezone | varchar(64) / — | 当时有效时区 |
| policy_version | bigint / — | 当时策略版本快照 |
| limit_snapshot | bigint / — | 当时额度，非负且在配置上限内；结算无需按旧额度拒绝实际费用 |
| reserved_tokens | bigint / — | 非负整数计费 Token，占用量快照 |

约束/索引：`PK(request_pk, policy_id)`；`INDEX(policy_id, period_start, request_pk)`。同请求最多四项，每项对应不同的 Org/App 日/月策略；新增策略时在维护屏障下可为在途请求回填项，已存在项的周期不改写；非本 Tenant/直属 Org/App 的策略禁止写入，由持有 Org 运行锁的应用事务校验。资源 FK 不证明跨表业务归属的全部规则。

### 5.3 `quota.runtime_orgs`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| org_id | uuid / — | PK；全局 UUID，预算 gate 仍按直属部门分组 |
| tenant_id | uuid / — | `(org_id,tenant_id)` FK → meta.orgs(id,tenant_id) |
| generation | uuid / — | 当前热状态代际；恢复时更换 |
| revision | bigint / 0 | 非负；每次确认热操作递增，用于检测回滚、丢失和跨存储部分成功 |
| state | text / `'rebuilding'` | `ready / rebuilding / unavailable` |
| rebuilt_at | timestamptz NULL / NULL | 最近一次从持久日志确认的重建时间 |
| updated_at | timestamptz / 当前时间 | 运行状态更新时间 |

约束/索引：`INDEX(tenant_id,org_id)` 支持租户运维列表。以此行锁序列化同直属 Org 的短预留/结算/重建，不在调用上游时持锁。不是持久 Token 计数表，也不对外提供“清空余额”接口。初次创建 `ready` 前必须纳入本周期既有 Usage。

## 6. 审计（2 表）

### 6.1 `audit.request_logs`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK；已认证请求可复用 request_pk，认证前失败也生成独立内部 ID |
| request_pk | uuid NULL / NULL | 历史软关联，不要求 meter 存在；有值时 UQ |
| request_id | varchar(128) / — | 非唯一关联标识 |
| occurred_at | timestamptz / — | 请求入站时间 |
| tenant_id, org_id, app_id, key_id | uuid NULL / NULL | 仅填已验证身份；不存完整 Key/prefix 原文以外的凭证 |
| logical_model | varchar(128) NULL / NULL | 已验证模型名 |
| upstream_id | uuid NULL / NULL | 最后实际尝试的上游 |
| upstream_model | varchar(256) NULL / NULL | 实际名称快照 |
| stream | boolean / false | 流式标记 |
| status_code | smallint NULL / NULL | 已提交状态；无响应可空 |
| error_code | varchar(64) NULL / NULL | 中途逻辑错误独立保存 |
| prompt_tokens, completion_tokens | bigint NULL / NULL | 不确定时空，不伪装精确值 |
| latency_ms | bigint / — | 非负、单调时钟计算 |
| fallback_used | boolean / false | 是否实际尝试备用 |
| created_at | timestamptz / 当前时间 | 写入时间 |

索引：`INDEX(tenant_id,occurred_at,id)`、`INDEX(tenant_id,org_id,occurred_at,id)`、`INDEX(tenant_id,org_id,app_id,occurred_at,id)`、`INDEX(request_id,occurred_at)`；全局平台查询需要 `INDEX(occurred_at, id)`。模型/状态过滤初版在有界租户时间扫描中筛选，实测再增复合索引。无资源外键；只平台可见未认证、无 Tenant 的失败；Tenant 管理员只能查询本租户，Org 管理员按子树、App 负责人按绑定查询。

### 6.2 `audit.admin_events`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| id | uuid / — | PK |
| request_id | varchar(128) / — | 管理请求关联标识，非唯一 |
| actor_user_id | uuid / — | 当时已验证的操作者，无资源 FK |
| actor_username | varchar(64) / — | 账号名快照 |
| tenant_id, org_id, app_id | uuid NULL / NULL | 目标范围历史快照；Tenant 级目标只填 tenant_id，平台资源可均空；下级非空必须有 tenant_id |
| action | varchar(64) / — | 固定事件类型，如 quota.updated/key.revoked |
| resource_type | varchar(64) / — | 受控资源类别 |
| resource_id | varchar(128) / — | 历史 ID 快照，兼容 UUID 和逻辑模型名 |
| before_safe, after_safe | jsonb / `'{}'` | 白名单字段快照；不含密码哈希、Key、密文或上游敏感 header |
| occurred_at | timestamptz / 当前时间 | 与成功变更同事务保存 |

索引：`INDEX(tenant_id,occurred_at,id)`、`INDEX(tenant_id,org_id,occurred_at,id)`、`INDEX(actor_user_id,occurred_at,id)`、`INDEX(occurred_at, id)`。如管理审计写入失败，敏感变更回滚，不使用数据面审计的可降级策略。

## 7. 运维（1 表）

### 7.1 `schema_migrations`

| 字段 | 类型 / 默认 | 语义与约束 |
|---|---|---|
| version | bigint / — | PK，正整数、单调新增 |
| name | varchar(128) / — | 可读迁移名称 |
| checksum | varchar(64) / — | 已执行 migration 的校验摘要，不能修改历史脚本来覆盖 |
| applied_at | timestamptz / 当前时间 | 成功事务提交时记录 |
| execution_ms | bigint / — | 非负，执行耗时 |

仅记录成功迁移；普通迁移与该行同事务提交。当前采用 pgx + 内嵌 SQL 的轻量 runner，不引入额外迁移框架；账本位于 public schema。execution_ms 记录该版本从开始到写入账本前的耗时，不含最终提交等待。非事务 DDL 的中间状态必须有单独显式流程，当前 runner 不支持此类迁移。

## 8. Redis 会话与热状态（不是额外 PG 业务表）

登录会话仅存 Redis，不建 PG 会话表。JWT + Redis 会话的字段、TTL、jti 原子续签、凭证版本和恢复失效见[设计说明 §4](tenant-and-session-revision.md#4-redis-在线会话)。登录会话不从 Usage/配额日志重建；丢失须重新登录。


| 键/数据 | 内容 | 生命周期与约束 |
|---|---|---|
| `lgw:auth:{user_uuid}:session:sid` JSON 字符串 | 用户/租户/部门、凭证版本、登录代际、绝对期限、当前及上一代 jti | 已实现的在线会话事实；JWT 本身不入库，TTL 有界，缺失 401，依赖不可用 503 |
| `lgw:quota:{tenant_uuid:org_uuid}:state` Hash | generation/revision、各 policy+period_start 的 used/reserved 及策略版本/限额 | 同 Tenant/直属 Org 的所有预算在一个原子操作中判定，Hash 内核对 Tenant/Org 身份；缺失整个 Hash 或单个预期桶都不当作 0；有未结算记录的桶不按普通 TTL 删除 |
| `lgw:qps:{tenant_uuid:org_uuid}:app_uuid` 有界窗口 | 时间窗口中的请求标记/计数 | QPS 算法由限流任务实现，窗口结束后自动清理；请求标记使用内部 ID，不信任外部 request_id |
| 配置通知频道 | 已提交的 data/auth version 提示 | 不是持久队列；丢消息由短 TTL 与在线事实校验兜底，不把通知作为唯一撤权机制 |

Redis Cluster 中涉及多个键的治理脚本必须使用相同 `{tenant_uuid:org_uuid}` hash tag；初版配额单 Hash 减少多键边界。脚本先完成所有输入、版本和数值检查再修改，脚本失败不能被假定为自动回滚。详见一致性文档。

## 9. 官方实现边界参考

这些资料用于约束设计可行性，不替代后续真实 PostgreSQL/Redis 集成测试：

- [PostgreSQL：约束、NULL 与外键](https://www.postgresql.org/docs/18/ddl-constraints.html)
- [PostgreSQL：显式锁](https://www.postgresql.org/docs/18/explicit-locking.html)
- [Redis：脚本与原子执行](https://redis.io/docs/latest/develop/programmability/eval-intro/)
- [Redis：Cluster hash tags](https://redis.io/docs/latest/operate/oss_and_stack/reference/cluster-spec/)
