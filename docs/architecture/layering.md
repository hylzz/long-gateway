# 当前项目分层与职责

本说明覆盖仓库当前全部生产代码，不把 PRD 中尚未实现的数据面、配额、上游等能力算作已交付模块。架构原则见 [ADR-0001](../adr/0001-ddd-four-layer.md)。

## 依赖边界

```text
HTTP / CLI → Application → Domain ← Infrastructure
                       app / cmd 负责装配
```

- Domain 定义状态、业务规则及所需端口，不依赖 Gin、Fx、pgx、Redis 或 Casbin。UUID 使用已有的纯值工具，不封装成新框架。
- Application 决定用例步骤与事务边界，只经领域端口访问外部系统。时间和随机标识在此产生，作为参数传入纯领域计算。
- Interface 处理请求解析、认证头、响应状态及协议中间件，不自行决定角色委派或首次改密白名单。
- Infrastructure 实现 SQL、锁、事务提交/回滚、Redis 原子比较更新，以及成熟密码/JWT/Casbin 库调用。
- `internal/app` 和 `cmd` 是装配入口，可以依赖各层。技术性迁移不需要经过虚构的业务聚合。

API 权限目录中的 HTTP method/路由模板是现有授权模型的资源标识，可以作为领域数据参与精确匹配；HTTP 请求解析、状态码和框架对象仍只属于接口或技术适配器。数据库唯一约束/外键与领域检查分别保障持久原子性和业务准入，不以删除数据库约束来证明分层。

## 当前代码逐项归属

| 模块 | Application / Domain | Interface / Infrastructure 与保留理由 |
|---|---|---|
| 登录 | `application/admin/login.go` 编排密码校验、账号复查及会话创建；`domain/admin/authentication.go` 判断账号和凭证状态 | HTTP 只收发登录报文；密码/JWT 适配器保留库调用和凭证格式校验 |
| 在线身份与续签 | `application/admin/session.go` 编排在线读和 CAS；Domain `Session` 决定匹配、续签窗口、绝对期限和上一代宽限 | Redis 负责有界反序列化、TTL 和原子比较替换；不决定是否应该续签 |
| 首次改密准入 | Domain `Identity.CheckAccess` 决定用例类别是否允许；Application 选择认证流程 | 路由显式标明身份、改密或管理类别；中间件不比较路径来决定业务白名单 |
| 改密 | `application/admin/password.go` 编排锁内复查、凭证变更、版本与审计；Domain 决定新旧密码及身份是否允许修改 | PG 仅执行读写；提交后 Redis 清理失败不伪装为数据库回滚 |
| 初始化 | `application/admin/bootstrap.go` 在锁外哈希、锁内复查并创建；Domain 定义内置角色和首次改密状态 | PG 只查询存在性和保存数据，不调用密码适配器，不覆盖既有账号 |
| 会话恢复 | `Application.InvalidateSessions` 调用持久代际端口 | CLI 负责参数、连接和错误输出；PG 原子递增。停流量/复核实例仍是运维前提，不自动清空 Redis |
| 账号/角色/API/菜单 | `UserService`、`RoleService`、`MenuService`、`PermissionCatalog` 各自编排资源用例，共用 `AuthorizationExecutor` 的事务边界；`Authority`、角色/菜单规则负责授权、继承、候选状态及最后管理员保护 | 资源 Handler 由 Fx 注入；仓储落实范围化 SQL、条件版本与关系约束 |
| 策略与部门范围 | `PolicySnapshot` 校验角色图并计算有效权限；`OrgSubtreeIDs` 拒绝循环或不完整范围 | Casbin 负责精确执行 API 权限匹配；PG 有界读取同 Tenant 的部门遍历事实 |
| 管理审计 | Application 选择动作、资源和安全前后视图，在同一业务事务内追加 `AuditEvent` | PG 负责序列化与插入；失败回滚业务事务，不输出密码、哈希或令牌 |
| 数据库迁移 | 无业务用例；显式部署操作 | `postgres/migrate.go` 保留版本校验、固定连接锁、DDL 与迁移记录原子提交 |
| 配置 | `config` 保存启动/协议配置值，不作为业务模型 | 配置适配器负责文件、环境变量、校验、监听；装配层原子发布合法 CORS 快照 |
| HTTP 通用能力 | 健康探针没有业务状态，不增加空应用服务 | 路由、CORS、请求标识、日志、异常恢复与错误封装留在 Interface |
| 服务和依赖生命周期 | 无业务规则 | `internal/app` 装配 Fx；基础设施负责连接、监听、优雅关闭，不搬到 Domain |

## 应用服务与命名边界

| 入口 | 应用类型 | 职责 |
|---|---|---|
| `AuthHandler` / 认证中间件 | `AuthService` | 登录、身份认证、续签、退出和改密 |
| `UserHandler` | `UserService` | 管理员账号查询与变更，独立限制创建账号的密码计算并发 |
| `RoleHandler` | `RoleService` | 角色维护、角色 API 权限和角色菜单授权 |
| `MenuHandler` | `MenuService` | 菜单维护和当前账号导航查询 |
| `APIHandler` | `PermissionCatalog` | API 权限目录查询 |

所有服务与 Handler 由 Fx 显式注入。资源用例实现放在对应服务，不集中到一个泛称的管理服务。`AuthorizationExecutor` 只维护身份复查、事务授权与提交前一致性检查；它没有公开的资源业务方法，也不依赖密码实现。`AuthorizationTransactions` / `AuthorizationStore` 表达同一个授权事务内的持久化能力，跨资源写入沿用同一事务与锁序，不因服务拆分而拆散一致性边界。

## 一致性责任

身份写入和管理写入使用同一授权事务实现：**授权 advisory lock → config_revision 行锁 → 回调中的事实读取与变更**。Application 决定哪些读写必须共同成功，Infrastructure 确保使用同一连接、提交和回滚；Domain 不持有数据库事务。

账号范围在查询阶段落实，不能为了“纯分层”先越界读全量账号再过滤。外键、唯一约束、条件版本更新、关联清理及被影响角色的版本推进仍作为持久化一致性保障，不替代领域准入检查。

Redis 与 PostgreSQL 不构成分布式事务：登录先成功写会话才返回凭证；改密先提交 PG，再尽力清理当前 sid；续签只更新仍存在的会话，竞争者复核返回的胜者。

## 回归约束

- `internal/app/architecture_test.go` 扫描非测试代码，防止反向依赖和核心层引入框架，另禁止 PG 仓储依赖密码/JWT 适配器。
- Domain 单测验证准入、续签、角色/菜单图、部门范围及不可变快照。
- Application 内存事务测试验证初始化/改密/管理变更的复查、版本、审计与失败回滚。
- HTTP 与真实 PG/Redis 集成测试验证协议、Fx 装配、并发初始化/改密、跨实例撤权及恢复行为。

这里描述的是当前实现边界，不代表已完成生产规模压测或自动故障转移演练。
