# V1 后端核心数据模型

日期：2026-12-20
状态：**设计基线。Tenant、部门树、管理范围、直属治理、禁用传播与 JWT + Redis 会话均已确认。控制面身份/授权切片已按 migration 0001–0004 落地；其余表和数据面能力仍是目标模型。**

本文描述当前 V1 目标模型。字段与协议以字典和一致性契约为准，身份和会话决定见 [ADR-0003](../adr/0003-admin-identity-and-session.md)，Tenant/部门边界见 [ADR-0006](../adr/0006-tenant-hierarchy-and-redis-session.md)。已建表、接口和验收见[开发文档](../development.md)。

## 1. 阅读入口与边界

- 本文：模型关系、范围、需求覆盖与已确认决策。
- [表结构字典](backend-table-dictionary.md)：候选字段、约束、索引与删除规则。
- [一致性与迁移契约](backend-consistency.md)：授权、配置发布、调用记录、配额恢复及场景走查。
- [ADR-0003（Accepted）](../adr/0003-admin-identity-and-session.md)：已确认的管理员身份边界、角色管理与会话规则。
- [ADR-0004（Accepted）](../adr/0004-resource-lifecycle-and-governance-contracts.md)：已确认的资源生命周期、出站白名单和 Token 配额口径。
- [ADR-0005（Accepted）](../adr/0005-authority-and-recovery-boundaries.md)：唯一授权事实来源、治理故障与恢复边界、明细保留。

依据：

- [V1 PRD](../prd/v1-prd.md)。
- [V1 架构](../architecture/v1-architecture.md)。
- 版本化产品范围见 PRD；本地 `.scratch/` 任务记录按仓库规则忽略，不以它作为已实现依据。
- [ADR-0001](../adr/0001-ddd-four-layer.md) 与 [ADR-0002](../adr/0002-postgres-meta-store.md)。

保持既有决定：DDD 四层、Domain 零框架依赖、pgx、显式 SQL migration、同一 PostgreSQL 保存 Meta/Usage/Audit、Redis 承担在线登录会话与共享热计数。本设计不新增 ORM、消息总线或数据库产品，也不设计 Key 级配额、多 Org 账号、复杂账单、控制面/数据面拆进程或前端页面。

## 2. 当前代码与目标的区别

当前仓库已通过显式 migration 建立控制面身份与授权表，并由 PostgreSQL Repository 与 JWT + Redis 在线会话支撑登录、账号、角色、API 授权和菜单接口。已落地的 PostgreSQL 对象为：`meta.tenants`、`meta.orgs`（仅身份字段）、`auth.roles`、`auth.admin_users`、`meta.config_revision`、`audit.admin_events`、`auth.api_permissions`、`auth.role_permissions`、`auth.menus`、`auth.role_menus`，以及 `public.schema_migrations`。会话只存在 Redis，没有 PostgreSQL 会话表。尚未创建 `auth.app_owners`、App/Key/上游/逻辑模型、计量、配额和请求审计表；Org 的治理字段也未加入。数据面代理、Tenant/Org CRUD API 与 Web 控制台尚未实现。

以下是**候选 V1 完整模型**，不是要求第一批 migration 一次性建完。已按功能创建当前切片需要的表，后续增量扩展。模型中的 PostgreSQL schema 名称用于所有权分组，不表示分库或独立服务。

## 3. 设计结论与确认范围

### 3.1 已有规格明确的规则

1. App 属于一个 Org，Org 属于一个 Tenant，Key 属于一个 App；数据面身份路径为 Key → App → Org → Tenant。Org 支持同 Tenant 父子层级。
2. Upstream 和 LogicalModel 是平台资源，只有平台角色能修改。
3. Key 仅保存哈希与前缀；上游凭证加密保存；管理员密码不能明文保存。
4. Org/App 的出站白名单取交集；未配置某层白名单表示该层不额外限制。
5. Chat/Embeddings 共用 Org/App Token 配额；没有 Key 级配额。
6. 流式配额允许软预留与实际超出预留后继续记账，不能承诺绝对零超支。
7. Usage 与请求审计必须能按租户范围查询；拒绝请求也应尽可能留下审计。

### 3.2 决策与确认状态

下表为当前已确认的业务边界。数值、字段和恢复步骤为工程实现基线，须在对应 ticket 中验证，不能视为已通过运行验收。

| 编号 | 已确认决策 | 原因与影响 |
|---|---|---|
| D1（已确认） | 单账号单角色；非平台账号只属于一个 Tenant、一个 Org；部门支持父子层级 | 归属不等于权限范围；不引入多部门成员表，客户与部门身份独立 |
| D2（已确认） | Role 由平台统一维护；scope 为 platform/tenant/org/app。Tenant 管理员管本租户，Org 管理员管本部门子树，App 负责人管本部门绑定 App；委派不可超自身权限/范围，Org 不得委派 tenant/platform 角色；继承限同 scope | 不引入 Org 自建角色；角色 scope 创建后不可修改是本稿的配套实现建议 |
| D3（已确认） | 权限关系表是唯一授权事实，Casbin 从它们加载只读派生策略；不另存第二套可独立修改的策略表 | 消除角色 CRUD 与 `casbin_rule` 双写；需自实现薄 PostgreSQL adapter，仍遵守 ADR-0002 |
| D4（已确认） | 初始化密码显式注入；JWT 绑定 Redis 会话，在线检查账号及凭证版本；登出撤销 sid，改密/禁用/删除使旧凭证失效，续签有绝对截止 | 会话仅在 Redis；会话缺失 401，Redis/PG 故障 503；恢复须作废旧会话 |
| D5（已确认） | Tenant/Org/App/LogicalModel 仅禁用；Tenant 禁用阻断全客户、Org 禁用阻断子树，不改写子状态；账号软删除；Key 仅吊销；slug、逻辑名和账号名不复用；Upstream 可在没有模型或白名单引用时硬删 | 保留历史身份和安全快照，展示名可以修改；不因资源禁用丢失用量归属 |
| D6（已确认） | 白名单 `null` 为这一层不限制，`[]` 为拒绝全部，非空列表仅取直属 Org/App 交集，Tenant/祖先 Org 不参与；两层均未配置时采用平台默认，生产默认拒绝，开发可显式放开 | 主允备拒不阻止主调用，只禁止切到该备用；显式模式防止删除最后一个绑定后意外全放行 |
| D7（已确认） | 仅直属 Org/App 日/月配额可并存，所有额度都满足才放行，不含 Tenant/祖先部门配额；按每请求向上取整的计费 Token 扣减，原始 Token 分开保存；自然周期依配置时区，提额不清零，改时区下周期生效 | 最多四个预算；四位权重精度和 status 的 period 查询参数为配套实现建议，不代表已单独确认其具体格式 |
| D8（已确认） | Redis 不可用或状态不可信时，启用治理的请求拒绝放行；持久日志用于恢复，不能把缓存缺失视为零 | 为保证恢复边界，初版增加每请求 PostgreSQL 日志与按直属 Org 短锁，Redis 治理键以 Tenant/Org 分区；吞吐代价必须实测 |
| D9（已确认） | V1 Usage 直接聚合幂等请求明细，不提前建第二套聚合表；明细默认保留 90 天，进行中与待恢复数据豁免清理 | 初版减少双写和对账面；超过查询预算时拒绝扩大查询，而不是无界扫描 |

### 3.3 实施约束

- Casbin sub 使用 RoleID，g(child,parent) 仅表达同 scope 角色继承；账号到角色由 PG 在线查询，数据范围单独执行。
- bootstrap 尚无管理员时必须提供显式密码，不能生成默认密码写日志；并发初始化不得覆盖已有凭证。
- 主上游通过授权即可调用；备用仅在实际切备前单独校验，备用无权不影响主调用成功。
- 配额上限和扣减统一使用 billable_tokens，raw tokens 独立保存；日/月并存必须明确目标周期，不隐式选择。
- Redis 原子操作不提供跨存储事务或持久恢复保证；使用 PG 日志、代际和操作版本检测与恢复，具体边界见一致性契约。

## 4. 实体关系

图中不列全部字段；完整字段以表结构字典为准。实线为当前数据的外键关系，历史事实的资源标识为快照，不强加资源存在性外键。

### 4.1 账号、角色与数据范围

```mermaid
erDiagram
    ROLES o|--o{ ROLES : parent_same_scope
    ROLES ||--o{ ADMIN_USERS : single_role
    TENANTS ||--o{ ORGS : departments
    ORGS o|--o{ ORGS : parent_same_tenant
    TENANTS o|--o{ ADMIN_USERS : single_tenant
    ORGS o|--o{ ADMIN_USERS : single_department
    ROLES ||--o{ ROLE_PERMISSIONS : grants
    API_PERMISSIONS ||--o{ ROLE_PERMISSIONS : permission
    ROLES ||--o{ ROLE_MENUS : visibility
    MENUS ||--o{ ROLE_MENUS : menu
    MENUS o|--o{ MENUS : parent
    ADMIN_USERS ||--o{ APP_OWNERS : responsible_for
    APPS ||--o{ APP_OWNERS : owners
    ORGS ||--o{ APPS : owns
```

非平台账号的单部门归属由非空 `tenant_id + org_id` 表达，复合外键校验部门所属 Tenant，不再建内容相同的 membership 表。`app_owners` 只表示 App 负责人，不把 API Key 使用者当作管理员。平台账号的 `tenant_id/org_id` 均为 NULL，不创建“特殊平台 Tenant/Org”。登录会话只在 Redis，不是本 ER 的 PostgreSQL 实体。

部门树决定 Org 管理员的子树数据范围，但不授予 API 权限。角色 scope 是范围类别，不是权限强弱顺序；API 角色继承不会把 org 升格为 tenant。Tenant/Org 管理者只能在自身范围中委派不超自身授权的角色；Org 管理者不得分配 tenant/platform scope。App 负责人仍只在本部门内显式绑定 App，不能凭部门父子关系管理子部门 App。

### 4.2 接入资源与路由

```mermaid
erDiagram
    TENANTS ||--o{ ORGS : departments
    ORGS o|--o{ ORGS : parent_same_tenant
    ORGS ||--o{ APPS : owns
    APPS ||--o{ API_KEYS : issues
    API_KEYS o|--o{ API_KEYS : rotated_from
    ORGS ||--o{ ORG_UPSTREAM_BINDINGS : restricts
    UPSTREAMS ||--o{ ORG_UPSTREAM_BINDINGS : allowed
    APPS ||--o{ APP_UPSTREAM_BINDINGS : restricts
    UPSTREAMS ||--o{ APP_UPSTREAM_BINDINGS : allowed
    UPSTREAMS ||--o{ LOGICAL_MODELS : primary
    UPSTREAMS o|--o{ LOGICAL_MODELS : fallback
    ORGS ||--o{ QUOTA_POLICIES : owns
    APPS o|--o{ QUOTA_POLICIES : optional_app_scope
```

LogicalModel 的 primary 与 fallback 直接作为字段组存储，不为仅两条固定路线引入通用路由引擎或独立规则 DSL。App 是否可用某模型，由 Tenant/完整祖先链/App 启停、模型及上游状态、当前身份及直属 Org/App 出站策略计算，不额外建立未被 PRD 要求的模型授权表。

### 4.3 调用、计量、配额与审计

```mermaid
erDiagram
    REQUESTS ||--o{ UPSTREAM_ATTEMPTS : attempts
    REQUESTS ||--o| USAGE_RECORDS : one_result
    REQUESTS ||--o| RESERVATIONS : optional_quota
    RESERVATIONS ||--o{ RESERVATION_ITEMS : budget_snapshots
    QUOTA_POLICIES ||--o{ RESERVATION_ITEMS : policy
    ORGS ||--o| RUNTIME_ORGS : quota_gate
```

- `meter.requests`：已认证的 Chat/Embeddings 请求持久执行记录，不是 HTTP 请求幂等缓存。
- `meter.upstream_attempts`：实际尝试的最小持久记录，用于区分“明确未调用”和“可能已经消耗”。
- `meter.usage_records`：每个内部请求最多一行计量结果；重试写入不会增加 request_count。
- `quota.reservations/items`：预留和各周期快照，用于恢复共享计数，不取代 Usage。
- `quota.runtime_orgs`：每 Org 的恢复代际与热操作版本，不是持久 Token 计数表。
- `audit.request_logs`：可降级的请求诊断副本，包括未认证拒绝；不作为配额账本。
- `audit.admin_events`：敏感管理操作的追加记录，和该管理变更同 PostgreSQL 事务提交。

后两者通过内部请求 ID 或外部 request_id 关联，不要求审计成功才能代理，不用审计表重建账本。

## 5. 存储与最小所有权

| 分组 | 候选表 | 权威数据 |
|---|---|---|
| auth | roles、admin_users、api_permissions、role_permissions、menus、role_menus、app_owners | 管理员身份和授权 |
| meta | tenants、orgs、apps、api_keys、upstreams、logical_models、org_upstream_bindings、app_upstream_bindings、quota_policies、config_revision | 可发布配置与配额策略 |
| meter | requests、upstream_attempts、usage_records | 调用执行与计量事实 |
| quota | reservations、reservation_items、runtime_orgs | 配额恢复所需的日志、桶快照与运行代际 |
| audit | request_logs、admin_events | 可查询的调用诊断与管理变更记录 |
| 运维 | schema_migrations | 迁移版本与校验和 |
| Redis | 在线登录会话；按 Tenant/直属 Org 分区的配额/QPS 热状态 | 会话是可丢失的在线事实；配额是从 PG 重建的热状态，恢复策略不同 |

V1 共 **26 张候选表（含运维迁移表）**，按需逐步创建。其中关联表承载实际多对多关系，不为每个对象额外创建历史版本表、通用事件表或空 Repository 接口。

## 6. 需求到模型的覆盖

未标注已实现的行仍是目标模型，对应表或 API 尚未交付。

| 需求 | 模型/契约 | 交付该能力的任务 |
|---|---|---|
| 登录、profile、登出、续签、改密、强制改密 | admin_users、Redis session；JWT + sid 在线有效性检查。**已实现** | account-rbac/01–02 |
| 账号/角色/API 权限、继承、即时生效 | roles、api_permissions、role_permissions、config_revision.auth_version。**已实现** | account-rbac/03 |
| 菜单可见性 | menus、role_menus，不替代 API 权限。**已实现**（导航 API，不含前端页面） | account-rbac/04 |
| 租户与 App 负责人隔离 | tenants、orgs.parent_id、apps、admin_users.tenant_id/org_id、app_owners；复合外键与显式 WHERE。Tenant/Org 身份表与账号归属约束已落地；Tenant/Org CRUD API、App 与 `app_owners` 未实现 | data-plane-proxy/01 |
| Key 颁发、过期、吊销、轮换 | api_keys；哈希、轮换关联、版本发布 | data-plane-proxy/02 |
| 上游与凭证 | upstreams；成熟加密实现与外部密钥 | data-plane-proxy/03 |
| 逻辑模型、主备、权重 | logical_models；引用与小数约束 | data-plane-proxy/04、07 |
| Chat、SSE、Embeddings、Models | requests、upstream_attempts；modality 与模型可用性规则 | data-plane-proxy/05–08 |
| 出站策略与 App QPS | 显式白名单模式、绑定表；App qps_limit 与 Redis 窗口 | data-plane-proxy/09–10 |
| 原始/计费 Token、估算、Usage | usage_records；幂等主键与有界 SQL 聚合 | data-plane-proxy/11 |
| Org/App 日/月配额、提额与余量 | quota_policies、reservations/items、runtime_orgs、Redis 热计数、admin_events | data-plane-proxy/12 |
| 多实例配置同步 | config_revision；提交后通知、短 TTL；安全状态在线检查。管理写入已递增 `auth_version` 并在线读库；数据面通知/快照同步未实现 | data-plane-proxy/13 |
| 调用审计与管理留痕 | request_logs、admin_events；失败策略分离。`audit.admin_events` 已落地；请求审计表未建 | data-plane-proxy/14 |
| 指标与保留 | 持久事实支撑统计，指标不另建表；生命周期清理 | data-plane-proxy/15 |
| YAML 导入 | 复用现有业务模型、事务与发布版本，不另建导入专属资源模型 | data-plane-proxy/16 |
| 部署、升级与组合验收 | schema_migrations、bootstrap 锁、会话/治理恢复代际与走查矩阵。迁移账本、bootstrap 与 `session_epoch` 命令已落地；数据面组合验收未做 | data-plane-proxy/17–18 |

## 7. 实施边界

当前共 26 张候选 PG 表。Tenant/部门关系、管理范围、直属治理、禁用传播和 Redis 会话已确认；V1 不开放账号调部门或部门重组。

业务表按垂直切片增量迁移。登录、账号、角色、API 授权和菜单切片已落地 Tenant/Org 最小身份、账号表、JWT + Redis 会话与显式迁移入口；其余表仍待后续切片。完成状态以版本化文档和代码为准。ER、字段及场景走查不代替数据库约束、并发和故障恢复验收。账号/会话相关集成测试见[开发文档](../development.md)；数据面与治理路径尚未做运行验收。
