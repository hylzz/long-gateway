# Long Gateway — V1 架构与模块边界

> 本文是当前 V1 目标架构，不是实现完成记录。产品范围见 [PRD](../prd/v1-prd.md)，当前决策见 [ADR 索引](../adr/README.md)，字段和恢复协议见[后端模型](../design/backend-data-model.md)。

| 属性 | 值 |
|------|-----|
| 状态 | 已定稿 |
| 版本 | V1.1 |
| 首版日期 | 2026-07-18 |
| 最近修订 | 2026-12-20 |
| 对应 PRD | [docs/prd/v1-prd.md](../prd/v1-prd.md) |

本文描述逻辑架构、部署拓扑与模块边界。实现已通过 ADR-0001/0002 选择 DDD 四层、Fx 和 pgx；这些既有决定不再作为待选项。当前仓库已实现 HTTP/配置、PG/Redis 连接、在线管理员认证、账号/角色/API 权限与菜单导航管理；完整资源治理、模型代理与计量仍待垂直切片实现。

---

## 1. 架构目标

| 目标 | 含义 |
|------|------|
| 统一入口 | 业务只连数据面 OpenAI 兼容 API |
| 治理前移 | 鉴权、白名单、配额、限流在到达上游前完成 |
| 控制面分离 | Admin/控制台/Usage 与代理路径在代码和授权上解耦；V1 同进程，拆进程为后续演进 |
| 可水平扩展 | 数据面无本地强状态；共享状态外置 |
| 可运维 | Compose 试用、Helm 生产、Prometheus 可刮取 |

## 2. 逻辑架构

```text
                    ┌─────────────────────────────────────────┐
                    │           Web Console (薄控制台)          │
                    └───────────────────┬─────────────────────┘
                                        │ HTTPS
                                        ▼
┌──────────────┐   Admin/Usage API   ┌──────────────────────────────────────┐
│ Platform Ops │ ──────────────────► │         Control Plane                 │
│ Tenant/Org   │                     │  Admin API · Usage API · Config CRUD  │
└──────────────┘                     └───────────────┬──────────────────────┘
                                                     │ 读写
                                                     ▼
                                          ┌────────────────────┐
                                          │  Config / Meta DB  │
                                          │ Tenant/Org/App/Key  │
                                          └─────────┬──────────┘
                                                    │ 订阅/拉取配置
┌──────────────┐   Bearer Key + OpenAI API          ▼
│ App / SDK    │ ──────────────► ┌──────────────────────────────────────────┐
│ (业务系统)    │                 │              Data Plane                   │
└──────────────┘                 │  Auth · Route · Quota · Proxy · Audit     │
                                 └───────┬─────────────┬─────────────┬───────┘
                         配额/限流状态     │             │             │ 审计/用量
                                         ▼             ▼             ▼
                                   ┌──────────┐  ┌──────────┐  ┌────────────┐
                                   │  Redis   │  │ Upstreams│  │ Usage Store│
                                   │ 热计数   │  │ LLM APIs │  │ + Audit    │
                                   └──────────┘  └──────────┘  └────────────┘

```

### 2.1 平面划分

| 平面 | 职责 | 流量特征 |
|------|------|----------|
| Data Plane | 代理 LLM 请求；鉴权、路由、配额、限流、fallback、审计埋点 | 高 QPS / 长连接流式 |
| Control Plane | 配置 CRUD、Usage 查询、审计查询 | 低流量、强一致可读 |
| Console | 人机界面，只调 Control Plane | 低流量 |
| State | 元数据、在线会话、治理热状态、用量/审计 | 按职责分表/键；V1 PG 同库 |

V1 的 Control Plane 与 Data Plane **同二进制/同进程部署**，以路由组、独立认证与模块边界隔离；生产可用多个相同 gateway 副本。双 Deployment 的分离模式不属于 V1 交付承诺。

逻辑图中的 Meta/Usage/Audit 是存储职责，同一 PostgreSQL 承载；Redis 除图中治理热计数，还被控制面用于在线登录会话。

## 3. 部署拓扑

### 3.1 试用：Docker Compose

```text
┌─────────────────────────────────────────────┐
│  compose project                            │
│  ┌─────────────┐  ┌────────┐  ┌──────────┐ │
│  │ gateway     │  │ redis  │  │ postgres │ │
│  │ (data+ctrl  │  │        │  │          │ │
│  │  UI待定)   │  │        │  │          │ │
│  └─────────────┘  └────────┘  └──────────┘ │
└─────────────────────────────────────────────┘
         │ 配置的 HTTP 端口；按 /v1、/admin/v1 分组
         ▼
      开发者本机 / 演示
```

### 3.2 生产：Kubernetes（Helm）

```text
Ingress / Gateway API（数据面与管理入口分别受访问策略保护）
             │
     Service/gateway
             │
     Deployment/gateway（N 个相同副本，data + control）
             │
       Redis · PostgreSQL（可外部托管）

Prometheus ──scrape──> Service/gateway /metrics（由 ServiceMonitor 配置）
```

**建议**：

- 数据面多副本；会话无粘滞（流式单请求单连接即可）
- V1 不单独伸缩控制面；管理入口按网络/路由策略限制，物理拆分另行交付
- 上游凭证、管理员 JWT 签名密钥和首次初始化密码经 Secret 注入，管理员 token 不作为静态共享密码
- V1 同 Pod 的网络策略不能按业务模块区分外网权限；只开放必要的上游出口。未来物理拆分后才可单独限制控制面出口

## 4. 请求路径（数据面）

### 4.1 Chat / Embeddings 主路径

```text
Client
  │  Authorization: Bearer sk-...
  ▼
[1] Transport      TLS / HTTP · 生成 request_id
  ▼
[2] Authenticate   Key → App → Org → Tenant；检查 Key/App、Tenant 及全部祖先部门状态
  ▼
[3] Validate       解析 body；校验 modality 与逻辑模型
  ▼
[4] Authorize Egress  primary 上游通过；实际切备前再校验 fallback
  ▼
[5] Rate Limit     App QPS / 全局 QPS
  ▼
[6] Prepare/Reserve 持久请求/预留意图；直属 Org + App 日/月最多四预算原子判定
  ▼
[7] Route          解析 Logical Model → primary upstream
  ▼
[8] Adapt & Proxy  先持久 attempt + 执行权校验，再方言翻译/转发/SSE
  │                   │ 失败且可重试
  │                   └─► fallback upstream → 再 [8]
  ▼
[9] Meter          合计所有尝试，单请求一次取整；PG Usage/终态，再同步 Redis
  ▼
[10] Audit         尽力写请求审计；不能以审计降级丢掉执行/计量事实
  ▼
Client ◄────────── 响应 / SSE
```

只对直属 Org/App 做配额与白名单治理，不继承 Tenant/祖先治理；启停则检查 Tenant 和整条祖先链。每次开始上游尝试前重新确认安全状态和执行权；短锁不跨外部 HTTP。具体事务/恢复见[一致性契约 §2–4](../design/backend-consistency.md#2-执行token-与-usage)。

### 4.2 Fallback 决策

```text
primary 调用
  ├─ 已向客户端输出流内容 → 不切备，不拼接两段响应
  ├─ 成功 → 返回
  ├─ 超时 / 网络错误 / 5xx → 若配置了 fallback 且通过白名单 → 调 fallback
  ├─ 4xx（除可配置的 429）→ 不 fallback，原样或映射错误返回
  └─ fallback 也失败 → 503 upstream_unavailable 或 504 upstream_timeout
```

## 5. 模块边界

模块按「可独立理解、可替换实现」切分。下图表示逻辑调用，不替代 DDD 的源码依赖规则：Repository port 在 Domain，Infrastructure 实现 port，Application 依赖抽象；不能据图让 Domain 反向依赖 pgx/Redis。账号、角色、API 授权与菜单管理由 Application 具名用例编排授权事务，Domain Authority 承担业务校验，Infrastructure 只落实读写、锁与提交。路由在 router.go 按组显式注册，直接绑定 AuthHandler/UserHandler/RoleHandler/MenuHandler/APIHandler 的具名方法，全部由 Fx 注入。

登录、会话、初始化、改密与恢复遵守同一分层：Application 编排端口，Domain 维护状态和准入规则，PG/Redis/JWT/Casbin 只承担具体适配。配置、迁移、日志和 HTTP 生命周期保留技术职责。当前完整代码归属与例外理由见[分层说明](layering.md)。

```text
┌────────────────────────────────────────────────────────────┐
│                        Interfaces                          │
│   dataapi (OpenAI) · adminapi · console · metrics          │
└─────────────┬───────────────────────────┬──────────────────┘
              ▼                           ▼
┌─────────────────────────┐   ┌─────────────────────────────┐
│      Proxy Pipeline     │   │       Control Services      │
│ auth · egress · ratelimit│   │ org · app · key · upstream  │
│ quota · route · adapt   │   │ logicalmodel · quota · usage │
└─────────────┬───────────┘   └──────────────┬──────────────┘
              ▼                              ▼
┌─────────────────────────┐   ┌─────────────────────────────┐
│     Upstream Adapters   │   │       Domain Repositories   │
│ openai · deepseek ·     │   │  meta · usage · audit       │
│ openai_compatible       │   │                             │
└─────────────────────────┘   └──────────────┬──────────────┘
                                             ▼
                              ┌─────────────────────────────┐
                              │     Infrastructure          │
                              │ DB · Redis · crypto · log   │
                              └─────────────────────────────┘
```

### 5.1 模块职责与边界

| 模块 | 职责 | 不做 |
|------|------|------|
| **dataapi** | HTTP 路由、OpenAI 请求/响应校验、SSE 封装、错误 envelope | 业务策略（配额算法等） |
| **adminapi** | Admin/Usage/Audit HTTP API | UI 渲染 |
| **console** | 薄前端；只调 adminapi | 直连数据库或数据面内部接口 |
| **auth** | Key 校验、实体状态、request 身份上下文 | 上游凭证管理 |
| **egress** | Org/App 白名单判定 | 模型选型 |
| **ratelimit** | QPS 计数与拒绝 | Token 配额 |
| **quota** | Token 预留/结算/硬限制 | QPS |
| **route** | 逻辑模型 → primary/fallback 选择 | HTTP 转发细节 |
| **adapt** | 上游方言、header、model 名改写 | 配额 |
| **proxy** | 真正的 HTTP 客户端调用、超时、流式拷贝 | 解析「该不该 fallback」之外的策略入口（策略由 pipeline 编排） |
| **upstream adapters** | 每类上游的差异（签名、base path、错误映射） | 感知 Org/App |
| **control services** | Tenant/部门树/App/Key/模型/配额及账号授权用例 | 代理热路径 |
| **usage** | 幂等单请求明细、结算与有界查询聚合 | 实时限流 |
| **audit** | 请求审计可降级并告警；敏感管理事件随变更同事务 | 充当计量账本；吞掉管理审计失败后仍提交变更 |
| **repositories** | 持久化抽象 | HTTP |
| **infrastructure** | DB/Redis/加密/日志/配置加载 | 领域规则 |

### 5.2 关键上下文对象

管道内传递不可变（或明确阶段可变）上下文，避免模块间偷传全局状态：

```text
RequestContext
  request_pk, request_id     # 内部幂等根与外部关联标识分离
  tenant_id, org_id, app_id, key_id
  logical_model
  modality                 # chat | embeddings
  stream
  selected_upstream        # 当前尝试
  fallback_used
  token_reservation_id
  started_at, budget_at      # Usage 时间与预算桶归属分别固定
  token_weight_snapshot
```

### 5.3 配置同步

- 控制面在同一 PG 事务内写资源、auth/data version 和所需敏感管理事件，提交后才发通知。
- 数据面使用版本匹配的完整不可变快照；pub/sub 与短 TTL 仅加速刷新，不能作为唯一撤权依据。新请求在线确认身份、Tenant/祖先状态与当前版本，PG 不可用时不靠旧缓存接流量。
- 无法加载当前版本时拒绝放行，不暴露半套策略；不在每个代理请求更新全局 config_revision。
- 数据面不修改控制面业务配置，但须写执行/预留/Usage 与恢复状态；不能把“只读配置”理解为数据面不写 PG。无需 V1 配置中心或全量推送产品。

### 5.4 控制面认证与授权

```text
JWTAuth（固定算法/签名/时间）
  → Redis 有效 sid/jti + PG 当前账号/credential_version/session_epoch
  → MustChangePwdGuard（只放 profile/改密/退出）
  → CasbinAuth（当前 auth_version 的只读派生策略）
  → DataScope（Tenant-first，再部门子树/绑定 App）
  → handler/application（写提交前再校验）
```

- 单角色、单 Tenant/部门归属（平台无归属），不等于只有本部门管理范围。四类范围按 PRD §5.2 与 ADR-0006，不从 JWT 旧角色、菜单或部门父子关系推导 API 权限。
- 同 scope 角色继承由角色/API 关系加载为不可变策略快照，sub 为 RoleID；不维护独立可写 Casbin 策略表。Domain 决定数据范围，Repository 在 SQL 中强制范围，不只在 handler 过滤；最后可用平台管理员保护和委派规则由 Domain 判断，Application 保证检查与写入处于同一授权事务中。
- 会话丢失/过期 401，PG/Redis 或可信登录代际不可确认 503；不回退纯 JWT。改密/禁用/软删先提交 PG 凭证版本，Redis 清理仅尽力；续签与登出不得重建已撤销 sid。
- Redis 状态回退可能复活旧 sid；恢复先关管理认证，在 PG 推进 session_epoch 并确认全部实例在线核验后再开放。治理 generation/revision 重建是另一条流程，不能互相替代。
- bootstrap 与显式迁移按[一致性契约 §6](../design/backend-consistency.md#6-迁移初始化与任务切片)执行；不打印密码，不在普通启动自动 DDL，不因重启重置已有账号。

## 6. 数据存储边界

| 存储 | 数据 | 访问方 |
|------|------|--------|
| Meta DB | Tenant, Org（parent_id）, App, Key（哈希）, Upstream（加密凭证）, Logical Model, Quota 定义 | 控制面读写；数据面读（经缓存） |
| Redis | 在线登录会话；QPS、配额热计数 | 控制面认证/会话；数据面治理及 status |
| Usage Store | 单请求计量明细，查询时聚合 | 数据面写；Usage API 读 |
| Audit Store | 请求审计、敏感管理事件 | 数据面尽力追加请求审计；控制面事务写管理事件，范围查询 |

V1 使用 **同一 PostgreSQL** 承载 Meta + 执行/预留日志 + Usage + Audit（分表/分 schema），Redis 承载可重建治理热计数及可丢失在线登录会话（两者恢复协议不同）。启用治理的路径不在 Redis 故障时回退本地计数或放行；每直属 Org 短锁不跨上游调用，代际与版本不明时停止新放行并恢复，见 ADR-0005。

### 6.1 密钥存储

```text
API Key（客户端）     : 仅保存哈希 + 前缀；明文只在创建/轮换响应出现一次
Upstream API Key      : 加密列 + 外部密钥版本元数据；受控解密，不给浏览器明文
Admin JWT             : 与数据面 Key 分离；Redis 在线会话，PG 当前身份/凭证/授权版本
```

## 7. 控制台边界

仓库中尚无 Web 控制台代码。前端视觉规范已确认，界面未做。

```text
Console (SPA 或轻服务端渲染)
  └── 仅依赖 /admin/v1/*
        ├── auth/admin-users/roles/menus/apis
        ├── tenants/orgs/apps/keys
        ├── logical-models / upstreams
        ├── quotas/status
        ├── usage
        └── audit-logs
```

禁止：

- 浏览器持有上游 api_key 明文（展示永远脱敏）
- 控制台直连 Redis/DB
- 控制台调用数据面 `/v1/chat/completions` 作为管理通道（调试台若需要，后期单列）

## 8. 可观测性架构

```text
Data/Control Plane
  ├── Prometheus /metrics   （pull）
  ├── Structured logs       （request_id 关联）
  ├── Request audit writer （可降级/可异步，失败告警）
  └── Execution/Usage/管理审计（持久事实，不能只交内存异步队列）
```

V1 **不强制** OTel Tracing；保留 request_pk/request_id 关联。Usage 默认从单请求明细有界聚合，默认 90 天保留，活跃桶、未结算/未知消费及恢复依赖豁免清理；无永久汇总报表。未知消费不能按超期或取消直接归零，具体见 ADR-0005 与一致性契约。

## 9. 信任与网络边界

```text
[企业应用网段] --Key--> [AI Gateway Data Plane]
                              │
                              ├--(白名单内)--> OpenAI / DeepSeek (公网)
                              └--(白名单内)--> 私有化 vLLM/OneAPI (内网)
[平台管理网段] --Admin--> [Control Plane / Console]
```

- 数据面与控制面建议不同 port 或不同 Ingress path，并独立鉴权
- 生产环境控制面不暴露公网，或加 VPN / 内网 LB

## 10. 模块交互示例

### 10.1 创建逻辑模型（控制面）

```text
Admin API
  → LogicalModelService（校验字段；依赖存在/active 在下列事务中复查）
  → PG 短事务：锁定依赖，保存模型 + 递增 data_version + 写安全管理事件
  → 事务提交
  → ConfigNotifier.publish(version) # 仅刷新提示；在线版本检查兜底
```

### 10.2 配额拒绝（数据面）

```text
Quota.reserve(tenant, direct_org, app, estimated)
  → 同直属 Org 短锁 + 持久意图 + Redis 同槽原子检查最多四预算
  → 确实额度不足：dataapi 返回 429 quota_exceeded
  → Redis/PG 故障或热状态不可信：返回 503 governance_unavailable 并恢复（不走超额分支）
  → 超额分支：metrics lgw_quota_exceeded_total；audit(status=429)
  → 故障分支：治理不可用指标/告警；audit(status=503)  # 两者均无上游调用
```

## 11. 演进与拆分点

当出现以下信号时，再拆进程（非 V1 必做）：

| 信号 | 动作 |
|------|------|
| 控制面发布拖累数据面 | 拆 Control Deployment |
| 审计写入拖慢 P99 | Audit 异步出站 + 专用 store |
| 多集群共用配置 | 引入配置中心或 GitOps reconcile |
| 需 SaaS 控制面 | 新拓扑；与 PRD 非目标冲突，单独立项 |

## 12. 与 PRD 的追踪矩阵

| PRD 能力 | 主要模块 |
|----------|----------|
| Chat/Embeddings/Models | dataapi, adapt, proxy, route |
| Key/App/部门/Tenant 身份 | auth, control/key, control/app, control/org, control/tenant |
| 管理认证、四范围、角色/菜单 | adminapi, admin auth, Casbin 派生策略, 范围化 repositories |
| 逻辑模型 + fallback | route, adapt, proxy |
| 出站绑定 | egress |
| Token 硬配额 | quota, usage |
| 轻度 QPS | ratelimit |
| Admin API / 控制台 | adminapi, console, control services。控制面账号/角色/菜单 API 已实现；控制台未实现 |
| Usage API / Prometheus / 审计 | usage, audit, metrics |

## 13. 文档职责与实施边界

- [ADR](../adr/README.md) 维护当前架构决定、理由与代价；管理员身份/会话见 ADR-0003，Tenant/部门边界见 ADR-0006。
- [模型/ER](../design/backend-data-model.md)负责关系与需求覆盖；[字典](../design/backend-table-dictionary.md)负责字段、复合键和索引；[一致性契约](../design/backend-consistency.md)负责锁序、跨存储故障、保留与显式迁移。架构正文不再复制完整表结构或工程超时。
- 26 张候选 PG 表按垂直功能增量创建，Redis 会话不计 PG 表数。控制面身份/授权/菜单的 migration 与 API 已落地；其余表、数据面 API、压测或故障注入尚未完成。吞吐、未知消费保守多占及 Redis 回退门禁联动须在后续切片实测。Web 控制台尚未实现。
- 任务领取、依赖、评论可留在被忽略的本地 `.scratch/`；长期有效约束不能只留在那里或聊天中。无新决策时修正文档，不新增重复 ADR。
