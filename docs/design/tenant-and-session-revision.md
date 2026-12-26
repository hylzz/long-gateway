# Tenant、部门树与登录会话设计

日期：2026-12-20
状态：设计基线；独立 Tenant、单部门账号、部门树、JWT + Redis 会话，以及管理范围/直属治理/禁用传播均获用户确认。认证、账号/角色授权和菜单切片已按增量迁移实施；完整治理模型仍待后续切片。

本页描述当前部门关系与登录会话协议，依据 [ADR-0003](../adr/0003-admin-identity-and-session.md) 和 [ADR-0006](../adr/0006-tenant-hierarchy-and-redis-session.md)。完整字段以[字典](backend-table-dictionary.md)为准，事务与恢复以[一致性契约](backend-consistency.md)为准。会话协议已实现，账号/会话集成测试见[开发文档](../development.md)；治理边界仍待运行验收。

## 1. 已确认的关系

```mermaid
erDiagram
    TENANTS ||--o{ ORGS : departments
    ORGS o|--o{ ORGS : parent_same_tenant
    TENANTS o|--o{ ADMIN_USERS : single_tenant
    ORGS o|--o{ ADMIN_USERS : single_department
    ORGS ||--o{ APPS : owns
    APPS ||--o{ API_KEYS : authenticates
```

平台账号的 tenant_id/org_id 都为空；其他账号都必须指定一个 Tenant 和一个 Org，复合外键证明部门属于该 Tenant。不存在“切换部门”或多部门成员关系。Tenant 管理员也只有一个归属部门，但可按 API 权限管理整个 Tenant；Org 管理员可管理本部门子树，归属和管理范围不混同。

## 2. 身份存储与约束

| 对象 | 约束 |
|---|---|
| `meta.tenants` | id、name、slug、status、时间/version；V1 仅禁用，稳定 slug 不复用，字段约束见字典 |
| `meta.orgs` | 非空 tenant_id、可空 parent_id；UQ(id,tenant_id)，父键 `(parent_id,tenant_id)` 引用 `(id,tenant_id)`；自引用 CHECK + 事务中祖先链检查 |
| `auth.admin_users` | tenant_id；平台两归属均 NULL，非平台两归属均非 NULL；`(org_id,tenant_id)` FK → orgs；单 role_id、单 org_id |
| `meta.apps` | 非空 tenant_id；`(org_id,tenant_id)` FK → orgs；UQ(id,org_id,tenant_id) 支撑下级资源 |
| Key / 负责人 / 白名单 / 配额 | 显式携带 tenant_id 并以复合 FK 检查所属 App/Org；不能仅在入口校验后任意组合各租户 UUID |
| requests / reservations / 审计 | 已验证的 tenant_id 连同 Org/App 历史快照保存；历史事实不因部门改父节点被重写 |
| attempts / Usage | 可经不可变 request_pk 取得 tenant_id，不机械重复字段；查询必须连接受范围约束的父请求 |
| Upstream / LogicalModel / 平台角色与权限目录 | 平台资源，不机械添加租户字段 |
| Redis 登录会话 | 按用户同槽的在线 sid/jti；账号与凭证版本保存在 PG |

V1 共 26 张候选 PostgreSQL 表，按垂直功能增量迁移；在线会话存 Redis，不建 PG 会话表。不设置 Tenant/祖先部门预算或白名单绑定表。

唯一范围采用以下工程基线：Tenant slug 全局唯一、不复用，name 全局唯一；Org name/slug 全局唯一，App slug 在 Org 内唯一，用户名全局唯一。部门层级不自动改变名称约束；如需 Tenant 内重复部门名称/slug，应单独调整契约和登录/路由兼容测试。展示名可修改，稳定标识不复用。

## 3. 部门树的工程边界

- 初版使用邻接表 parent_id，不预建 closure table、物化路径或通用组织图。
- 父节点同 Tenant；同一 Tenant 的结构修改在短事务中串行化并检查整条祖先链，不能只防 parent_id=id。
- 工程基线允许多个根部门；根以 parent_id=NULL 表达，不创建虚假“平台部门”。
- 读取树和子树需有深度、节点数、查询超时边界；具体上限是实现参数。
- V1 不开放部门跨 Tenant 移动或改父节点接口，parent_id 创建后不可变；父子层级不要求同时交付重组能力。账号也不开放调部门接口。将来需要移动时应明确权限回收、历史解释和治理重算，再增量实现。
- 角色继承与部门祖先关系各自独立。不能用部门 parent_id 直接产生 Casbin API 权限。

## 4. Redis 在线会话

当前键为 `lgw:auth:{user_uuid}:session:sid`，值为 JSON 字符串，按用户同槽便于当前会话的原子校验/续签。会话至少保存：

| 数据 | 用途 |
|---|---|
| user_id、tenant_id、org_id | 与在线账号归属核对；平台归属为空，不由客户端自行指定 |
| credential_version | 与 PostgreSQL 当前版本核对，改密/禁用后的旧会话不可再用 |
| session_epoch | 与 PostgreSQL 权威登录代际核对，隔离 Redis 恢复前旧会话 |
| issued_at、absolute_expires_at | 登录起点和固定会话截止时间 |
| current_jti、current_token_issued_at、token_expires_at | 当前 token 代际和签发 claims，供幂等并发续签 |
| previous_jti、previous_issued_at、previous_expires_at、previous_valid_until | 有界并发续签宽限，不能突破旧 JWT exp 或会话期限 |

TTL 不超过会话绝对有效期；会话缺失不能用 JWT 自动补建。用户会话索引仅作清理优化，不能成为失效的唯一依据；初版不必为“全端退出”扫描全库 Redis。

登录顺序：校验密码 → PostgreSQL 复查账号/凭证版本/登录代际 → 成功写 Redis 会话 → 返回 JWT。失败不返回可用凭证。创建期间账号改密/禁用时，随后请求仍因在线版本核对被拒绝。

管理请求：JWT 验签/时间 → Redis 原子读取有效 sid 与 jti → PG 当前账号/归属/凭证版本/登录代际及授权版本 → API 权限与 Tenant/Org/App 范围。JWT 中的角色、Tenant 或 Org 不可覆盖在线事实。各存储读取不是跨存储事务；写用例仍须在提交前重新检查安全状态，已通过校验的在途请求不保证回溯撤销。

续签用 Redis 原子比较完整会话快照并更新代际，遇上一代并发请求只返回同一组当前 claims，不再次续签。登出删除 sid；重复退出幂等，Redis 错误不能假报已撤销成功。密码变更/禁用/软删先在 PostgreSQL 提交凭证版本，再尽力清理 Redis；清理失败不重新接受旧版本 token。

当前续签协议使用 `X-New-Token`、`X-New-Expires-At`（UTC RFC3339）响应头，控制面 CORS 自动暴露二者。默认临期窗口 5 分钟、上一代宽限最多 30 秒；宽限不超过旧 token 或绝对期限。改密、退出不自动续签。改密成功返回 204 后必须重新登录。

### Redis 状态回退

`meta.config_revision` 保存正数 `session_epoch`（工程基线），JWT 和 Redis 会话都绑定该值。可导致旧 sid 复现的恢复/故障转移必须先关闭管理认证入口，在 PostgreSQL 递增 epoch、让全部实例在线读取新 epoch 后，才重新开放登录。epoch 不能仅存在同一个可能回退的 Redis 中。

对可能丢撤销写入的自动故障转移，在运维联动与 epoch 更新未验证前，不允许自动恢复管理认证流量。不能声称一个 TTL 或普通健康检查就解决了已删除会话复活。PostgreSQL 自身时间点恢复需要停服审查和重新失效所有会话，由交付验收覆盖。

缺失会话返回 401；Redis/PG 不可用或无法确认可信登录代际返回 503。会话日志不得包含完整 JWT、密码、Redis 序列化凭证原文。不承诺故障后保留既有登录；会话丢失须重新登录。

## 5. 管理与治理边界

1. **管理范围**：平台管理员跨 Tenant；Tenant 管理员管本 Tenant；Org 管理员管本部门及子部门；App 负责人仍只管本部门内被绑定的 App。Tenant/Org 管理员只能在其数据范围内分配可委派角色且不超自身权限，Org 不得分配 tenant/platform scope；角色由平台统一维护。
2. **预算和白名单**：V1 仅请求直属 Org + App 参与白名单交集和日/月预算，不自动加入 Tenant 或祖先 Org。即便父部门额度耗尽，其子部门也不因此超额；但父部门 disabled 时仍阻断子树，这是独立启停规则。
3. **禁用**：Tenant 禁用拒绝其全部新模型调用；部门禁用阻断本部门及子树，不批量改写子节点状态。恢复时仍检查从 Tenant 到 App 的各自状态，不复活吊销 Key，不归零配额。控制面资源禁用不等于删除管理员账号，具备当前权限的管理者仍可执行受控恢复；不据此扩大任何管理范围。

## 5.1 场景例子

Tenant T 中，A 是 B 的父部门，C 与 A 同级。归属 A 的 Org 管理员可按权限管理 A/B，不能管理 C；归属 A 的 App 负责人仍不能管理 B 的 App。Tenant 管理员无论归属 A/B/C，管理范围均为 T。

B 的请求只使用 B + App 的预算/白名单，不计 A 的预算限制；A 禁用则阻断 B 的新调用。重新启用 A 时，如果 B 本身 disabled，B 仍不可调用。不同 Tenant 的 A 即使 UUID 被客户端拼接，也不得通过复合外键或范围校验。

## 6. 实施与验收

- Tenant 为安全边界，直属 Org 为预算原子单位；新调用在线检查 Tenant 与整个祖先链启停。
- 首批及后续控制面 migration 已落地 Tenant/Org 最小身份、账号、登录代际、管理事件、API 权限和菜单；登录/profile/登出/续签/改密覆盖真实 Redis 与 PG，不建 PG 会话表。
- 必测场景：跨 Tenant 绑定被 FK 拒绝、部门父子跨 Tenant/循环、兄弟部门越权、Redis 丢会话重新登录、恢复 sid 被 epoch 拒绝、续签与登出并发、改密后 Redis 清理失败仍拒绝旧 JWT。其中会话与账号范围场景已有集成测试；部门创建 API 与 App 绑定仍未交付。
- 尚未实现或测试的治理约束、并发和恢复流程不得标记运行验收通过。
