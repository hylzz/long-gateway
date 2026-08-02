Status: ready-for-agent

# Spec: 数据面 OpenAI 兼容代理与 Token 治理（PRD V1 功能）

## Problem Statement

企业同时使用公有云 LLM 与私有化 OpenAI 兼容推理服务，业务系统直连各供应商面临协议碎片化、Token 成本无法按 Org/App 分摊与封顶、敏感应用可能误调公有云上游、缺乏统一审计与可观测。
需要一个自托管 AI Gateway，业务只改 Base URL + API Key，即可用逻辑模型别名统一调用多模型，并获得 Token 级成本治理。

## Solution

实现 PRD V1 的数据面（OpenAI 兼容代理 + 鉴权/配额/限流/fallback/审计）与控制面剩余 CRUD（Org/App/Key/Upstream/LogicalModel/Quota）及用量可观测。
所有功能按 DDD 四层架构落地，复用项目骨架与账号权限 spec 的基础设施。

## User Stories

### 身份与组织管理（控制面）

1. 作为平台管理员，我想创建 Org（含 slug、出站白名单、metadata），以便按组织隔离用量与策略
2. 作为平台管理员，我想查看/更新/禁用 Org，以便管理组织生命周期（禁止硬删有用量的 Org）
3. 作为 Org 管理员，我想在本 Org 下创建 App（含 slug、QPS 限制、出站白名单），以便业务应用接入
4. 作为 Org 管理员，我想查看/更新/禁用本 Org 的 App
5. 作为 App 负责人，我想为 App 创建 API Key（明文仅展示一次），以便业务系统调用数据面
6. 作为 App 负责人，我想查看 Key 列表（不含明文）、吊销/轮换 Key，以便密钥生命周期管理
7. 作为平台管理员，我想登记 Upstream（type、base_url、加密凭证、超时），以便配置上游供应商
8. 作为平台管理员，我想查看/更新/删除 Upstream（被逻辑模型引用时拒绝删除 409）
9. 作为平台管理员，我想创建 Logical Model（id、modality、primary、可选 fallback、token_weight），以便业务用逻辑名调用
10. 作为平台管理员，我想查看/更新/禁用 Logical Model

### 数据面 - 代理

11. 作为调用方应用，我想 `POST /v1/chat/completions` 用逻辑模型名调用，以便不感知上游细节
12. 作为调用方应用，我想支持 `stream=false` 非流式响应，以便同步调用
13. 作为调用方应用，我想支持 `stream=true` SSE 流式响应，以便流式场景
14. 作为调用方应用，响应中 `model` 回写逻辑模型名，以便客户端一致
15. 作为调用方应用，响应头含 `X-Request-Id`、`X-Logical-Model`、`X-Fallback-Used`，以便排查与可观测
16. 作为调用方应用，我想 `POST /v1/embeddings` 调用 embeddings 模型，Token 计入同一配额
17. 作为调用方应用，我想 `GET /v1/models` 返回当前 Key 所属 App 可用的逻辑模型列表，以便发现可用模型
18. 作为系统，请求中的 `model` 必须是已启用逻辑模型，否则 400 invalid_model
19. 作为系统，用 chat 模型调 embeddings 或反之返回 400 modality_mismatch

### 数据面 - 上游适配与 Fallback

20. 作为系统，支持 `openai`、`deepseek`、`openai_compatible` 三类上游适配（方言、header、model 名改写）
21. 作为系统，主上游连接失败/超时/5xx 时自动切换 fallback 上游（若配置且通过白名单）
22. 作为系统，4xx（除可配置 429）不触发 fallback，原样返回上游错误
23. 作为系统，主备均失败返回 503 upstream_unavailable 或 504 upstream_timeout
24. 作为调用方应用，fallback 触发时我无需改代码，仅感知延迟增加

### 数据面 - 鉴权与治理

25. 作为调用方应用，我用 `Authorization: Bearer <api_key>` 鉴权
26. 作为系统，无效/吊销/过期 Key 返回 401 invalid_api_key
27. 作为系统，按 Org/App 白名单交集判定出站上游，未授权返回 403 upstream_not_allowed
28. 作为系统，App QPS 超限返回 429 rate_limited（与配额错误码区分）
29. 作为系统，Org/App Token 配额用尽返回 429 quota_exceeded（body 标明 scope=org|app）
30. 作为 Org 管理员，我想为 Org/App 设置 Token 配额（period=day|month、limit_tokens、timezone）
31. 作为 Org 管理员，我想查看 Org/App 配额余量与 reset_at
32. 作为平台管理员，我想调高配额（操作写审计）

### 计量与可观测

33. 作为系统，Chat/Embeddings 优先用上游 `usage` 计量 Token，缺失时网关侧估算（标明"估算"）
34. 作为系统，流式在流结束/断开后完成计量落库
35. 作为系统，流式开始前按 max_tokens 做软预留防止并发击穿配额，结束后按实际结算多退少补
36. 作为系统，`token_weight` 用于异价模型折算，配额扣减用 `billable_tokens`
37. 作为管理员，我想通过 `GET /admin/v1/usage` 按维度（Org/App/逻辑模型/时间粒度）查询用量
38. 作为运维，我想通过 Prometheus `/metrics` 刮取请求/Token/配额/限流/上游错误/fallback 指标
39. 作为管理员，我想通过 `GET /admin/v1/audit-logs` 按条件查询单次调用审计日志

### 错误处理

40. 作为调用方应用，所有非 2xx 错误返回统一 envelope `{ "error": { code, message, type, param, request_id, details } }`
41. 作为系统，按 PRD §7.5.1 错误码表返回稳定的机器码（invalid_request/invalid_model/quota_exceeded/...）

## Implementation Decisions

### DDD 四层落位

- **Domain 层** `internal/domain/`：
  - `org/` 聚合根 `Org`（含 `AllowUpstream` 不变式、`Disable()` 方法）
  - `app/` 聚合根 `Application`（含 `AssignQuota`、`BindUpstreams` 方法，跨聚合用 OrgID 引用）
  - `apikey/` 聚合根 `APIKey`（含 `Revoke`、`Rotate` 方法，跨聚合用 AppID 引用）
  - `upstream/` 聚合根 `Upstream`（含凭证领域服务 `CredentialCipher` port）
  - `logicalmodel/` 聚合根 `LogicalModel`（含 `SelectPrimary`、`SelectFallback` 方法、`token_weight`）
  - `quota/` 聚合根 `Quota`（含 `Reserve`、`Settle`、`CheckRemaining` 方法，状态机 day/month）
  - `proxy/` 领域服务 `RequestPipeline`（编排鉴权->白名单->限流->配额->路由->适配->代理->计量->审计）
  - `proxy/` 值对象 `RequestContext`、`UpstreamSelection`
  - 各聚合 `repository.go` 接口定义
  - `shared/` 值对象 `TokenUsage`、`Money` 等
- **Application 层** `internal/application/`：
  - `org/`、`app/`、`apikey/`、`upstream/`、`logicalmodel/`、`quota/` 各自 command/query + AppService
  - `proxy/` `ProxyAppService` 编排数据面请求管道
  - `usage/` `UsageAppService` 查询用量
- **Interface 层** `internal/interfaces/http/`：
  - `dataapi/` `/v1/*`：`ChatCompletionsHandler`、`EmbeddingsHandler`、`ModelsHandler`；中间件 `KeyAuth`、`RateLimit`、`QuotaReserve`
  - `adminapi/` `/admin/v1/*`：Org/App/Key/Upstream/LogicalModel/Quota/Usage/AuditLog handler
  - `metrics/` `/metrics`：Prometheus handler
- **Infrastructure 层** `internal/infrastructure/`：
  - `persistence/mongo/` 各 Repository 实现 + Document + converter
  - `upstreamadapter/` `openai`、`deepseek`、`openai_compatible` adapter（实现 Domain `UpstreamClient` port）
  - `quota/` Redis 实现 `TokenBucket`/`INCR` 预留结算
  - `ratelimit/` Redis 滑动窗口
  - `crypto/` 上游凭证加解密（port 在 Domain，实现在此）
  - `metrics/` Prometheus collector
  - `tokencount/` tiktoken 或等价估算

### 配额判定顺序（PRD §8.1）

Domain `proxy.RequestPipeline` 按此顺序编排（业务规则集中在领域层）：
1. 鉴权与 Org/App/Key 状态
2. 解析逻辑模型与 modality
3. 出站白名单（primary 与 fallback 上游都必须通过白名单）
4. QPS 限流
5. Token 配额：检查 Org 与 App 余量（允许软预留估算）
6. 转发上游；失败按规则 fallback
7. 以实际 usage 入账；多退少补预留

Application 层只编排"取-调-存-发"，if/else 业务规则在 Domain。

### 流式与预扣（PRD §8.2）

- 流式开始前按 `max_tokens`（无则逻辑模型/全局默认估算上限）软预留
- 流结束后按实际 usage 结算，释放差额
- 实际超出预留导致超配额：本次已产生 token 仍记账，后续请求 429（V1 不回溯中断已结束流）

### Token 权重（PRD §8.3）

- `billable_tokens = raw_total_tokens * token_weight`
- 配额扣减用 `billable_tokens`
- Usage API 返回 `total_tokens`（原始），控制台按权重展示

### 上游适配（PRD §6.1 F-D04）

- `UpstreamClient` port 在 Domain 定义，方法如 `ChatCompletion(ctx, req) (resp, usage, err)`、`Embeddings(...)`
- 三个 adapter 在 Infrastructure 实现：`openai`、`deepseek`、`openai_compatible`
- adapter 负责方言翻译、header、model 名改写、错误映射
- `proxy` 领域服务不感知上游类型，只调 port

### 配置同步（架构 §5.3）

- V1 用"内存缓存 + 短 TTL + 控制面变更通知"
- 数据面只读"已发布配置视图"
- 控制面 CRUD 后 bump 版本号 / pub-sub 通知数据面失效缓存

### 存储（架构 §6）

- Meta DB（MongoDB）：Org、App、Key（哈希）、Upstream（加密凭证）、LogicalModel、Quota
- Redis：QPS 滑动窗口、配额预留/计数
- Usage/Audit：V1 同一 MongoDB 分集合（后续可拆）
- API Key 仅存哈希+前缀，明文只在创建/轮换响应出现一次
- Upstream 凭证加密字段，解密仅在 adapter
- 不使用 AutoMigrate；集合由文档自然演进，索引通过显式 `CreateOne`/`CreateMany` 在启动时按需创建（如 org_id、app_id、created_at、status_code 等查询字段索引）

### Prometheus 指标（PRD F-O02）

`lgw_requests_total`、`lgw_request_duration_seconds`、`lgw_tokens_total`、`lgw_quota_exceeded_total`、`lgw_rate_limited_total`、`lgw_upstream_errors_total`、`lgw_fallback_total`，标签按 PRD 定义。

### 审计日志（PRD F-O03）

每条请求记录：request_id、timestamp、org_id、app_id、key_id(脱敏)、logical_model、upstream_id、upstream_model、stream、status_code、error_code、prompt_tokens、completion_tokens、latency_ms、fallback_used。
写失败策略：降级记本地日志，不阻塞代理（实现 ADR 定）。

### 中间件链（数据面 `/v1/*`）

```
RequestMeta -> Recovery -> AccessLog
  -> KeyAuth（Bearer sk-... 解析 Key->App->Org，拒绝 401 invalid_api_key）
  -> ValidateModel（解析 model、modality，拒绝 400 invalid_model/modality_mismatch）
  -> Egress（白名单判定，拒绝 403 upstream_not_allowed）
  -> RateLimit（App QPS，拒绝 429 rate_limited）
  -> QuotaReserve（Org/App 预留，拒绝 429 quota_exceeded）
  -> ProxyHandler（路由->适配->代理->fallback->计量->审计）
```

### 接口规格

完全按 PRD §7 实现：数据面 `/v1/chat/completions`、`/v1/embeddings`、`/v1/models`；控制面 `/admin/v1/orgs`、`/apps`、`/keys`、`/upstreams`、`/logical-models`、`/quotas`、`/usage`、`/audit-logs`；错误 envelope 按 §7.5。

### 部署（PRD §9）

- Docker Compose：gateway + mongodb + redis，`:8080` 数据面 `:8081` admin/ui
- Helm chart 生产：数据面多副本、控制面少副本、Prometheus ServiceMonitor

## Testing Decisions

### 测试 seam：数据面 OpenAI 兼容代理端到端

`POST /v1/chat/completions` 全链路验证核心价值路径。只测外部行为。

**好测试的标准**：
- 用有效 Key 调用 `POST /v1/chat/completions`（mock 上游返回固定响应 + usage），返回 200，响应 `model` 为逻辑模型名，`X-Request-Id` 等头就位
- 用无效/吊销 Key 调用返回 401 invalid_api_key
- 用不存在/禁用的逻辑模型名返回 400 invalid_model
- 用 chat 模型调 embeddings 返回 400 modality_mismatch
- 上游不在白名单返回 403 upstream_not_allowed
- App QPS 超限返回 429 rate_limited（错误码与配额区分）
- Org/App 配额用尽返回 429 quota_exceeded（body 标明 scope）
- 主上游 5xx 时自动 fallback 到备上游（若配置且通过白名单），响应头 `X-Fallback-Used: true`
- 主上游 4xx 不触发 fallback
- 流式请求正确返回 SSE，流结束后用量落库
- `GET /v1/models` 只返回该 App 可用且启用的模型
- 审计日志记录了请求的关键字段
- Prometheus `/metrics` 暴露 PRD 定义的指标

**被测模块**：`internal/interfaces/http/dataapi/`、`internal/application/proxy/`、`internal/domain/proxy/` 及各业务聚合、`internal/infrastructure/upstreamadapter/`、`internal/infrastructure/quota/`、`internal/infrastructure/ratelimit/`

**测试 prior art**：项目无既有测试。上游用 mock HTTP server 模拟 openai/deepseek/openai_compatible 响应；配额/限流用真实或 miniredis；DB 用 testcontainers MongoDB 或 mongo-memory-server。

### 其他测试

- Domain 聚合单测覆盖业务规则（Quota 状态机、LogicalModel 选型、Org 白名单不变式）
- Application 层用内存 Repository 测编排
- 上游 adapter 用 mock server 测方言翻译与错误映射

## Out of Scope

- 供应商原生协议透传 / 双模 API
- 按内容智能选模型
- 加权多上游分流（只做主备 fallback）
- Key 级 Token 配额
- 提示词脱敏、内容审核、注入检测
- 多模态（图像/音频）、Assistants
- SaaS 多租户托管、控制面与数据面分离部署
- 完整 OpenTelemetry 分布式追踪
- 控制台审批流、复杂账单/发票
- MCP / Agent 工具流量治理
- Web 控制台前端实现（本 spec 只提供 Admin API）
- Admin JWT/Casbin 鉴权（见账号权限 spec，本 spec 复用其控制面鉴权）

## Further Notes

- 本 spec 依赖项目骨架 spec 就位（HTTP、配置、DB、Redis、路由、中间件骨架）
- 本 spec 的控制面 `/admin/v1/*` 鉴权复用账号权限 spec 的 JWT+Casbin+OrgScope 中间件
- gin-vue-admin 探索报告见 [探索 agent](7eae9958-309a-4ad0-95e2-63f4ee4bbbb3)
- 本 spec 覆盖 PRD 里程碑 M1-M4 全部功能
- 开放问题（PRD §11）本 spec 决策：Admin 鉴权用 JWT（账号权限 spec）；配额/限流后端用 Redis；控制台技术栈与是否同进程由后续 ADR；上游凭证用本地加密密钥（KMS 留后续）
- ADR 建议：ADR-0003 配额与限流后端选型（Redis 强一致）；ADR-0004 上游凭证加密方式；ADR-0005 审计写失败降级策略
