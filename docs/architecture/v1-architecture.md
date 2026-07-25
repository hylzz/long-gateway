# Long Gateway — V1 架构与模块边界

| 属性 | 值 |
|------|-----|
| 状态 | 已定稿 |
| 版本 | V1.0 |
| 日期 | 2026-07-18 |
| 对应 PRD | [docs/prd/v1-prd.md](../prd/v1-prd.md) |

本文描述 V1 的逻辑架构、部署拓扑与模块边界，**不绑定具体语言框架**（实现阶段另立 ADR）。

---

## 1. 架构目标

| 目标 | 含义 |
|------|------|
| 统一入口 | 业务只连数据面 OpenAI 兼容 API |
| 治理前移 | 鉴权、白名单、配额、限流在到达上游前完成 |
| 控制面分离 | Admin/控制台/Usage 与高流量代理路径解耦（进程可合可分） |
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
│ / Org Admin  │                     │  Admin API · Usage API · Config CRUD  │
└──────────────┘                     └───────────────┬──────────────────────┘
                                                     │ 读写
                                                     ▼
                                          ┌────────────────────┐
                                          │  Config / Meta DB  │
                                          │  Org App Key Model │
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
                                   │ (可选)   │  │ LLM APIs │  │ + Audit    │
                                   └──────────┘  └──────────┘  └────────────┘
                                         ▲
                                         │ scrape
                                   ┌──────────┐
                                   │Prometheus│
                                   └──────────┘
```

### 2.1 平面划分

| 平面 | 职责 | 流量特征 |
|------|------|----------|
| Data Plane | 代理 LLM 请求；鉴权、路由、配额、限流、fallback、审计埋点 | 高 QPS / 长连接流式 |
| Control Plane | 配置 CRUD、Usage 查询、审计查询 | 低流量、强一致可读 |
| Console | 人机界面，只调 Control Plane | 低流量 |
| State | 元数据 DB、配额/限流存储、用量/审计存储 | 按组件拆分 |

V1 允许 Control Plane 与 Data Plane **同二进制/同进程部署**（简化自托管），但代码模块边界必须清晰，以便后续拆分。

## 3. 部署拓扑

### 3.1 试用：Docker Compose

```text
┌─────────────────────────────────────────────┐
│  compose project                            │
│  ┌─────────────┐  ┌────────┐  ┌──────────┐ │
│  │ gateway     │  │ redis  │  │ postgres │ │
│  │ (data+ctrl  │  │        │  │          │ │
│  │  +console)  │  │        │  │          │ │
│  └─────────────┘  └────────┘  └──────────┘ │
└─────────────────────────────────────────────┘
         │ :8080 data   :8081 admin/ui
         ▼
      开发者本机 / 演示
```

### 3.2 生产：Kubernetes（Helm）

```text
                    Ingress / Gateway API
                           │
              ┌────────────┴────────────┐
              ▼                         ▼
     Service/data-plane          Service/control-plane
     Deployment (N replicas)     Deployment (1..N)
              │                         │
              └──────────┬──────────────┘
                         ▼
              Redis · PostgreSQL (或云托管)
                         │
                         ▼
              ServiceMonitor → Prometheus
```

**建议**：

- 数据面多副本；会话无粘滞（流式单请求单连接即可）
- 控制面可较少副本
- 上游凭证与 Admin Token 经 Secret 注入
- 网络策略：仅数据面可访问外网 LLM；控制面可不具外网（按企业要求）

## 4. 请求路径（数据面）

### 4.1 Chat / Embeddings 主路径

```text
Client
  │  Authorization: Bearer sk-...
  ▼
[1] Transport      TLS / HTTP · 生成 request_id
  ▼
[2] Authenticate   Key → App → Org；检查 disabled/revoked
  ▼
[3] Validate       解析 body；校验 modality 与逻辑模型
  ▼
[4] Authorize Egress  primary/fallback 上游 ∈ 白名单
  ▼
[5] Rate Limit     App QPS / 全局 QPS
  ▼
[6] Quota Reserve  Org + App Token 预留（流式/非流式）
  ▼
[7] Route          解析 Logical Model → primary upstream
  ▼
[8] Adapt & Proxy  方言翻译 · 转发 · SSE 透传
  │                   │ 失败且可重试
  │                   └─► fallback upstream → 再 [8]
  ▼
[9] Meter          读取/估算 usage · 结算预留 · 写 Usage
  ▼
[10] Audit         写审计日志
  ▼
Client ◄────────── 响应 / SSE
```

### 4.2 Fallback 决策

```text
primary 调用
  ├─ 成功 → 返回
  ├─ 超时 / 网络错误 / 5xx → 若配置了 fallback 且通过白名单 → 调 fallback
  ├─ 4xx（除可配置的 429）→ 不 fallback，原样或映射错误返回
  └─ fallback 也失败 → 503 upstream_unavailable 或 504 upstream_timeout
```

## 5. 模块边界

模块按「可独立理解、可替换实现」切分。箭头表示依赖方向（允许向下依赖，禁止反向）。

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
| **control services** | Org/App/Key/Upstream/LogicalModel/Quota 用例 | 代理热路径 |
| **usage** | 聚合写入与查询 | 实时限流 |
| **audit** | 追加写审计；查询 API | 阻塞代理（写失败策略：降级记本地日志，不拖垮请求——实现 ADR 定） |
| **repositories** | 持久化抽象 | HTTP |
| **infrastructure** | DB/Redis/加密/日志/配置加载 | 领域规则 |

### 5.2 关键上下文对象

管道内传递不可变（或明确阶段可变）上下文，避免模块间偷传全局状态：

```text
RequestContext
  request_id
  org_id, app_id, key_id
  logical_model
  modality                 # chat | embeddings
  stream
  selected_upstream        # 当前尝试
  fallback_used
  token_reservation_id
  started_at
```

### 5.3 配置同步

| 模式 | 说明 | V1 建议 |
|------|------|---------|
| 同步读 DB | 每请求查元数据 | 可用但有延迟与压力 |
| 内存缓存 + 失效 | 控制面变更后通知数据面 | **推荐**：短 TTL + pub/sub 或版本号 |
| 全量推送 | 配置中心 | 非 V1 必需 |

**边界**：数据面只读「已发布配置视图」；所有写操作走控制面服务。

## 6. 数据存储边界

| 存储 | 数据 | 访问方 |
|------|------|--------|
| Meta DB | Org, App, Key（哈希）, Upstream（加密凭证）, Logical Model, Quota 定义 | 控制面读写；数据面读（经缓存） |
| Redis（或等价） | QPS 滑动窗口、配额预留/计数 | 数据面；控制面读 status |
| Usage Store | 用量明细/聚合 | 数据面写；Usage API 读 |
| Audit Store | 审计日志 | 数据面写；Audit API 读 |

V1 可用 **同一 PostgreSQL** 承载 Meta + Usage + Audit（分表/分 schema），Redis 专责热计数。若无 Redis，单节点可用内存限流（**文档标明不支持多副本准确限流**）。

### 6.1 密钥存储

```text
API Key（客户端）     : 仅保存哈希 + 前缀；明文只在创建/轮换响应出现一次
Upstream API Key      : 加密列或外部 Secret 引用；解密仅在 adapt/proxy
Admin Token           : 与数据面 Key 分离；同样哈希或由 IdP 托管（开放问题）
```

## 7. 控制台边界

```text
Console (SPA 或轻服务端渲染)
  └── 仅依赖 /admin/v1/*
        ├── orgs/apps/keys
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
  └── Audit/Usage writers   （异步队列可选）
```

V1 **不强制** OTel Tracing；预留 `request_id` 与日志字段以便 V1.5 接入。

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
  → LogicalModelService.validate(primary/fallback upstream 存在且 active)
  → Repository.save
  → ConfigNotifier.bump(version)   # 数据面缓存失效
```

### 10.2 配额拒绝（数据面）

```text
Quota.reserve(org, app, estimated)
  → Redis INCR/令牌桶失败
  → dataapi 返回 429 quota_exceeded
  → metrics lgw_quota_exceeded_total
  → audit(status=429)  # 无上游调用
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
| 三层身份 | auth, control/key, control/app, control/org |
| 逻辑模型 + fallback | route, adapt, proxy |
| 出站绑定 | egress |
| Token 硬配额 | quota, usage |
| 轻度 QPS | ratelimit |
| Admin API / 控制台 | adminapi, console, control services |
| Usage API / Prometheus / 审计 | usage, audit, metrics |

## 13. 修订记录

| 版本 | 日期 | 说明 |
|------|------|------|
| V1.0 | 2026-07-18 | 定稿后首版架构与模块边界 |
