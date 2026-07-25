# Long Gateway — V1 产品需求文档（PRD）

| 属性 | 值 |
|------|-----|
| 状态 | 已定稿 |
| 版本 | V1.0 |
| 日期 | 2026-07-18 |
| 来源 | grilling 共识（企业中台 AI Gateway） |

---

## 1. 背景与问题

企业同时使用公有云 LLM（如 OpenAI、DeepSeek）与私有化 OpenAI 兼容推理服务（如 vLLM / OneAPI）。业务系统若直连各供应商，将面临：

- 协议与鉴权碎片化，换模型成本高
- Token 成本无法按组织/应用分摊与封顶
- 敏感应用可能误调用公有云上游
- 缺乏统一审计与可观测

传统 API 网关缺少 Token 感知、逻辑模型、LLM 流式与用量治理。需要专用 AI Gateway。

## 2. 产品定位

**一句话**：面向企业内部平台/中台的自托管 AI 网关，以 OpenAI 兼容协议统一接入多模型，并提供 Token 级成本治理。

| 维度 | 定义 |
|------|------|
| 首要客户 | 企业内部平台 / 中台团队 |
| 次要用户 | 业务应用开发者（少改代码接入） |
| 主价值 | 多模型统一接入 |
| 副价值 | Token 成本与用量治理 |
| 交付形态 | 仅自托管（Compose 试用 / Helm 生产） |

## 3. 目标与非目标

### 3.1 V1 目标

1. 业务仅改 Base URL + API Key，即可通过逻辑模型别名调用 OpenAI / DeepSeek / 私有化上游。
2. 主上游失败时可自动切换备用上游（简易 fallback）。
3. 按 Org / App 实施 Token 硬配额；超额返回 429。
4. 按 Org / App 绑定允许出站的上游，未授权调用被拒绝并审计。
5. 提供 Admin API、简易 Web 控制台、Usage API、Prometheus 指标。

### 3.2 成功指标（验收向）

| 指标 | 目标 |
|------|------|
| 接入改动量 | 现有 OpenAI SDK 仅改 base_url + api_key + model（逻辑名）即可跑通 Chat / Embeddings |
| Fallback | 主上游持续 5xx/超时后，备上游接管；调用方可感知延迟增加，但不应必须改代码 |
| 配额一致性 | 控制台、Usage API、实际拒绝行为三者对同一 App 的用量/余量一致（允许秒级延迟） |
| 出站控制 | 未在白名单的上游调用 100% 被拒绝 |
| 可部署性 | `docker compose up` 可本地试用；Helm chart 可部署到 K8s 并刮取指标 |

### 3.3 明确非目标（V1 不做）

1. 供应商原生协议透传 / 双模 API
2. 按内容智能选模型
3. 加权多上游分流（只做主备 fallback）
4. Key 级 Token 配额
5. 提示词脱敏、内容审核、注入检测
6. 多模态（图像/音频）、Assistants 等非 Chat/Embeddings API
7. SaaS 多租户托管、控制面与数据面分离
8. 完整 OpenTelemetry 分布式追踪
9. 控制台审批流、复杂账单/发票
10. MCP / Agent 工具流量治理

### 3.4 V1.5 候补

规则脱敏与内容审核、加权路由、OTel、更多供应商深适配、更丰富告警与导出。

## 4. 用户与角色

| 角色 | 说明 | 典型操作 |
|------|------|----------|
| 平台管理员 | 全局运维 | 创建 Org、登记上游、全局策略、调高配额 |
| Org 管理员 | 事业部/租户负责人 | 管理 App、Org 配额、出站白名单 |
| App 负责人 | 业务系统负责人 | 管理 Key、查看用量与审计 |
| 调用方应用 | 机器身份 | 使用 Key 调用数据面 API |

## 5. 领域对象

| 对象 | 说明 |
|------|------|
| Organization（Org） | 租户/组织；拥有预算级 Token 配额与默认出站策略 |
| Application（App） | 业务应用；用量归属主维度；拥有 App 级配额与出站绑定 |
| API Key | 挂在 App 下；仅鉴权与轮换/吊销；不做 Token 配额 |
| Upstream | 上游供应商实例（类型、endpoint、凭证、超时等） |
| Logical Model | 逻辑模型别名；映射主/备上游与上游真实 model 名 |
| Quota Policy | Org/App 的 Token 配额（周期、额度） |
| Usage Record | 聚合或明细用量（用于 Usage API / 控制台） |
| Audit Log | 单次调用审计（身份、模型、上游、Token、结果） |

### 5.1 身份层级

```
Organization
 └── Application
      └── API Key  (1..n)
```

请求鉴权路径：`API Key → App → Org`，所有计量与配额按 App 累计，并向上占用 Org 配额。

## 6. 功能需求

### 6.1 数据面 — OpenAI 兼容代理

#### F-D01 Chat Completions

- 路径：`POST /v1/chat/completions`
- 支持 `stream=false` 与 `stream=true`（SSE）
- 请求/响应字段以 OpenAI Chat Completions 为准；网关透传业务可识别字段，必要时做上游方言翻译
- 响应中的 `model` 建议回写**逻辑模型名**（便于客户端一致）；上游原始名写入审计

#### F-D02 Embeddings

- 路径：`POST /v1/embeddings`
- Token 计量计入同一套 Org/App 配额（可按模型单价配置，见 8.3）

#### F-D03 Models 列表

- 路径：`GET /v1/models`
- 返回当前 Key 所属 App **有权使用**的逻辑模型列表（非上游原始目录全集）

#### F-D04 上游适配（V1）

| 上游类型 | 说明 |
|----------|------|
| `openai` | OpenAI 官方 API |
| `deepseek` | DeepSeek API（按 OpenAI 兼容或官方差异做适配） |
| `openai_compatible` | 通用 OpenAI 兼容（vLLM、OneAPI 等），可配置 base_url |

#### F-D05 逻辑模型与 Fallback

- 业务请求中的 `model` 必须是已启用的逻辑模型 ID/名
- 每个逻辑模型配置：`primary` + 可选 `fallback`
- Fallback 触发条件（V1）：
  - 连接失败、超时
  - 上游 HTTP 5xx
  - 上游返回可重试的网络错误
- **不因** 4xx（除 429 可配置外）自动 fallback；避免把客户端错误打到备模型
- V1 不对 429 默认 fallback（可选配置，默认关闭），防止备上游被限流流量打爆

#### F-D06 出站上游绑定

- Org 与 App 均可配置 `allowed_upstream_ids`
- 生效规则：请求最终选中的上游必须 ∈（App 白名单 ∩ Org 白名单）
  - 若某层未配置白名单，视为该层「不额外限制」（仍受另一层约束）
  - 若两层都未配置，平台可设全局默认（建议生产强制至少一层有配置）
- 拒绝时返回 `403` + 错误码 `upstream_not_allowed`

### 6.2 数据面 — 鉴权、配额、限流

#### F-D07 鉴权

- 支持 header：`Authorization: Bearer <api_key>`
- 无效/吊销/过期 Key → `401` + `invalid_api_key`
- Key 状态：`active` | `revoked`

#### F-D08 Token 计量

- Chat：优先使用上游 `usage`；若缺失则用网关侧估算（tiktoken 或等价，文档标明「估算」）
- Embeddings：同上
- 流式：在流结束（或上游断开）后完成计量落库；配额预扣策略见 8.2

#### F-D09 Token 硬配额

| 维度 | 是否支持 | 周期（V1） |
|------|----------|------------|
| Org | 是 | 日 / 月（配置二选一或同时存在时取更严） |
| App | 是 | 日 / 月 |
| Key | 否 | — |

- 超额：`429` + `quota_exceeded`，body 标明是 org 还是 app
- 管理员可通过 Admin API / 控制台调高配额；操作写审计

#### F-D10 轻度 QPS 限流

- 默认按 App 维度 QPS（可配置）
- 可选全局限流（保护网关进程）
- 触发：`429` + `rate_limited`
- 与配额错误码区分，便于客户端与监控分流

### 6.3 控制面 — Admin API 与控制台

#### F-C01 Admin API

管理：Org、App、Key、Upstream、Logical Model、Quota、出站白名单。  
鉴权：独立 Admin Token 或 mTLS（实现阶段二选一，PRD 要求「与数据面 Key 分离」）。

#### F-C02 Web 控制台（薄）

必做页面/能力：

1. 登录（对接 Admin 凭证）
2. Org / App 列表与详情
3. Key 创建 / 轮换 / 吊销（密钥明文仅创建时展示一次）
4. 逻辑模型列表与主备配置（只读+基础编辑）
5. 用量看板（按 Org/App/模型/时间）
6. 配额余量与调高配额
7. 审计日志查询（筛选：时间、App、模型、状态码）

不做：审批流、发票、复杂 BI。

### 6.4 用量与可观测

#### F-O01 Usage API

- 聚合查询：维度 Org / App / logical_model / 时间粒度（hour/day）
- 字段含：request_count、prompt_tokens、completion_tokens、total_tokens、error_count

#### F-O02 Prometheus 指标（V1 最小集）

| 指标（建议名） | 类型 | 标签 |
|----------------|------|------|
| `lgw_requests_total` | counter | org, app, logical_model, status |
| `lgw_request_duration_seconds` | histogram | org, app, logical_model |
| `lgw_tokens_total` | counter | org, app, logical_model, direction=prompt\|completion |
| `lgw_quota_exceeded_total` | counter | org, app, scope=org\|app |
| `lgw_rate_limited_total` | counter | app |
| `lgw_upstream_errors_total` | counter | upstream, reason |
| `lgw_fallback_total` | counter | logical_model |

#### F-O03 审计日志

每条请求至少包含：

`request_id, timestamp, org_id, app_id, key_id(脱敏), logical_model, upstream_id, upstream_model, stream, status_code, error_code, prompt_tokens, completion_tokens, latency_ms, fallback_used`

## 7. 接口规格

### 7.1 约定

- 数据面 Base path：`/v1`
- 控制面 Base path：`/admin/v1`
- Usage API Base path：`/admin/v1/usage`（或 `/v1/usage` 仅 Admin 可访问；V1 采用 Admin 前缀）
- JSON；时间一律 UTC ISO8601
- 错误响应统一 envelope（见 7.5）

### 7.2 数据面 API

#### 7.2.1 `POST /v1/chat/completions`

**Headers**

| 名 | 必填 | 说明 |
|----|------|------|
| Authorization | 是 | `Bearer <api_key>` |
| Content-Type | 是 | `application/json` |
| X-Request-Id | 否 | 若缺失由网关生成并回写 |

**Request body（关键字段）**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 逻辑模型名 |
| messages | array | 是 | OpenAI messages |
| stream | boolean | 否 | 默认 false |
| temperature | number | 否 | 透传 |
| max_tokens | integer | 否 | 透传 |
| top_p | number | 否 | 透传 |
| stop | string \| array | 否 | 透传 |
| user | string | 否 | 透传；可写入审计 |
| tools / tool_choice | object | 否 | V1 透传；不保证所有上游支持 |
| response_format | object | 否 | 透传（上游不支持则返回 400） |

**Response（非流式）**：OpenAI Chat Completion 对象；附加网关 header：

| Header | 说明 |
|--------|------|
| X-Request-Id | 请求 ID |
| X-Logical-Model | 逻辑模型 |
| X-Upstream-Id | 实际上游（可选，生产可关闭以免泄露拓扑） |
| X-Fallback-Used | `true` \| `false` |

**Response（流式）**：`text/event-stream`，chunk 格式兼容 OpenAI SSE；结束计量后不强制多推业务事件（用量以审计/Usage 为准）。

#### 7.2.2 `POST /v1/embeddings`

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 逻辑模型名 |
| input | string \| array | 是 | 文本或文本数组 |
| encoding_format | string | 否 | 透传 |
| dimensions | integer | 否 | 透传（若上游支持） |
| user | string | 否 | 透传 |

#### 7.2.3 `GET /v1/models`

**Response**

```json
{
  "object": "list",
  "data": [
    {
      "id": "chat-default",
      "object": "model",
      "created": 1710000000,
      "owned_by": "long-gateway",
      "permission": [],
      "root": "chat-default",
      "parent": null
    }
  ]
}
```

`id` 为逻辑模型名。仅返回该 App 可用且启用的模型。

### 7.3 控制面 Admin API

鉴权：`Authorization: Bearer <admin_token>`

#### 7.3.1 Organizations

**`POST /admin/v1/orgs`**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| name | string | 是 | 唯一显示名 |
| slug | string | 是 | URL 友好唯一标识 |
| status | string | 否 | `active` \| `disabled`，默认 active |
| allowed_upstream_ids | string[] | 否 | 出站白名单 |
| metadata | object | 否 | 扩展标签 |

**Response**：`201` + Org 对象（含 `id`, `created_at`, …）

**`GET /admin/v1/orgs`** — 分页列表：`page`, `page_size`, `q`  
**`GET /admin/v1/orgs/{org_id}`**  
**`PATCH /admin/v1/orgs/{org_id}`** — 可更新 name/status/allowed_upstream_ids/metadata  
**`DELETE /admin/v1/orgs/{org_id}`** — 软删除或禁用（V1 推荐 `status=disabled`，禁止硬删有用量 Org）

#### 7.3.2 Applications

**`POST /admin/v1/orgs/{org_id}/apps`**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| name | string | 是 | |
| slug | string | 是 | Org 内唯一 |
| status | string | 否 | `active` \| `disabled` |
| allowed_upstream_ids | string[] | 否 | |
| qps_limit | integer | 否 | App QPS；null 表示仅用全局默认 |
| metadata | object | 否 | |

**`GET /admin/v1/orgs/{org_id}/apps`**  
**`GET /admin/v1/apps/{app_id}`**  
**`PATCH /admin/v1/apps/{app_id}`**  
**`POST /admin/v1/apps/{app_id}/disable`**

#### 7.3.3 API Keys

**`POST /admin/v1/apps/{app_id}/keys`**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| name | string | 是 | 备注名 |
| expires_at | string | 否 | ISO8601；空表示永不过期 |

**Response `201`**

| 字段 | 说明 |
|------|------|
| id | Key ID |
| name | |
| token | **仅此响应返回一次**的完整密钥 |
| token_prefix | 用于列表展示的前缀 |
| created_at | |
| expires_at | |

**`GET /admin/v1/apps/{app_id}/keys`** — 不含完整 token  
**`POST /admin/v1/keys/{key_id}/revoke`**  
**`POST /admin/v1/apps/{app_id}/keys/{key_id}/rotate`** — 颁发新 key 并可选吊销旧 key（`revoke_old: true` 默认）

#### 7.3.4 Upstreams

**`POST /admin/v1/upstreams`**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| name | string | 是 | |
| type | string | 是 | `openai` \| `deepseek` \| `openai_compatible` |
| base_url | string | 是 | 上游 Base URL |
| api_key | string | 是 | 上游凭证（存储加密） |
| timeout_ms | integer | 否 | 默认 60000 |
| status | string | 否 | `active` \| `disabled` |
| default_headers | object | 否 | 额外头 |

**`GET /admin/v1/upstreams`** — 列表不返回完整 api_key  
**`GET /admin/v1/upstreams/{id}`** — 默认脱敏  
**`PATCH /admin/v1/upstreams/{id}`**  
**`DELETE /admin/v1/upstreams/{id}`** — 若被逻辑模型引用则拒绝 `409` + `upstream_in_use`

#### 7.3.5 Logical Models

**`POST /admin/v1/logical-models`**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| id | string | 是 | 逻辑名，如 `chat-default`；全局唯一 |
| display_name | string | 否 | |
| modality | string | 是 | `chat` \| `embeddings` |
| status | string | 否 | `active` \| `disabled` |
| primary | object | 是 | 见下 |
| fallback | object | 否 | 同 primary 结构；可 null |
| token_weight | number | 否 | 配额计量权重，默认 1.0（见 8.3） |

`primary` / `fallback` 对象：

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| upstream_id | string | 是 | |
| upstream_model | string | 是 | 上游真实 model 名 |
| timeout_ms | integer | 否 | 覆盖上游默认超时 |

**`GET /admin/v1/logical-models`**  
**`GET /admin/v1/logical-models/{id}`**  
**`PATCH /admin/v1/logical-models/{id}`**  
**`DELETE /admin/v1/logical-models/{id}`** — 禁用或删除；推荐先 `status=disabled`

#### 7.3.6 Quotas

**`PUT /admin/v1/orgs/{org_id}/quotas`**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| period | string | 是 | `day` \| `month` |
| limit_tokens | integer | 是 | 周期内 total_tokens 上限 |
| timezone | string | 否 | 默认 `UTC`；用于日/月边界 |

**`PUT /admin/v1/apps/{app_id}/quotas`** — 同上  

**`GET /admin/v1/orgs/{org_id}/quotas/status`**

```json
{
  "org_id": "org_xxx",
  "period": "month",
  "limit_tokens": 10000000,
  "used_tokens": 1234567,
  "remaining_tokens": 8765433,
  "reset_at": "2026-08-01T00:00:00Z"
}
```

**`GET /admin/v1/apps/{app_id}/quotas/status`** — 同上结构（含 app_id）

### 7.4 Usage API

**`GET /admin/v1/usage`**

| Query | 类型 | 必填 | 说明 |
|-------|------|------|------|
| org_id | string | 否 | |
| app_id | string | 否 | |
| logical_model | string | 否 | |
| start | string | 是 | ISO8601 |
| end | string | 是 | ISO8601 |
| granularity | string | 否 | `hour` \| `day`，默认 day |

**Response**

```json
{
  "granularity": "day",
  "points": [
    {
      "ts": "2026-07-01T00:00:00Z",
      "org_id": "org_xxx",
      "app_id": "app_yyy",
      "logical_model": "chat-default",
      "request_count": 120,
      "prompt_tokens": 40000,
      "completion_tokens": 12000,
      "total_tokens": 52000,
      "error_count": 3
    }
  ]
}
```

**`GET /admin/v1/audit-logs`**

| Query | 说明 |
|-------|------|
| org_id / app_id / logical_model | 过滤 |
| status_code | 可选 |
| error_code | 可选 |
| start / end | 必填 |
| page / page_size | 分页 |

### 7.5 错误模型

所有非 2xx JSON 错误（含数据面）：

```json
{
  "error": {
    "code": "quota_exceeded",
    "message": "Application monthly token quota exceeded",
    "type": "rate_limit_error",
    "param": null,
    "request_id": "req_xxx",
    "details": {
      "scope": "app",
      "limit_tokens": 1000000,
      "used_tokens": 1000000,
      "period": "month"
    }
  }
}
```

| 字段 | 说明 |
|------|------|
| code | 稳定机器码（见下表） |
| message | 人类可读 |
| type | 兼容 OpenAI 风格分类（可选映射） |
| param | 出错字段名 |
| request_id | |
| details | 可选结构化上下文 |

#### 7.5.1 错误码表

| HTTP | code | 场景 |
|------|------|------|
| 400 | `invalid_request` | JSON/字段不合法 |
| 400 | `invalid_model` | 逻辑模型不存在或对 App 不可用 |
| 400 | `modality_mismatch` | 用 chat 模型调 embeddings 等 |
| 401 | `invalid_api_key` | Key 缺失/错误/吊销/过期 |
| 401 | `invalid_admin_token` | Admin 鉴权失败 |
| 403 | `upstream_not_allowed` | 出站白名单拒绝 |
| 403 | `app_disabled` / `org_disabled` | 实体禁用 |
| 404 | `not_found` | Admin 资源不存在 |
| 409 | `conflict` | slug 冲突等 |
| 409 | `upstream_in_use` | 删除仍被引用的上游 |
| 429 | `quota_exceeded` | Token 配额用尽 |
| 429 | `rate_limited` | QPS 限流 |
| 502 | `upstream_error` | 上游返回无法转换的错误 |
| 503 | `upstream_unavailable` | 主备均不可用 |
| 504 | `upstream_timeout` | 上游超时（主备皆超时或无备） |
| 500 | `internal_error` | 网关内部错误 |

流式场景：若响应头已发送后失败，通过 SSE 错误 chunk 或直接断连；审计记 `status_code`/`error_code`。客户端应依赖 `X-Request-Id` 排查。

## 8. 关键业务规则

### 8.1 配额判定顺序

单次请求放行前（非流式）/ 流式开始前：

1. 鉴权与 Org/App/Key 状态
2. 解析逻辑模型与 modality
3. 出站白名单（按 primary；若将 fallback，fallback 上游也必须通过白名单，否则该备不可用）
4. QPS 限流
5. Token 配额：检查 Org 与 App 余量（V1 允许「预留估算」见 8.2）
6. 转发上游；失败则按规则 fallback
7. 以实际上游 usage 入账；多退少补预留

### 8.2 流式与预扣（V1）

- 流式开始前：按 `max_tokens`（若无则用逻辑模型或全局默认估算上限）做**软预留**，防止并发击穿配额
- 流结束后：按实际 usage 结算；释放预留差额
- 若实际超出预留导致超配额：本次已产生的 token 仍记账；后续请求 429（V1 不回溯中断已结束流）

### 8.3 Token 权重

- `logical_model.token_weight` 用于异价模型折算：`billable_tokens = raw_total_tokens * token_weight`
- 配额扣减使用 `billable_tokens`
- Usage API 同时返回 `total_tokens`（原始）与可选 `billable_tokens`（V1 若工期紧可只返回原始 + 权重配置，控制台按权重展示）

### 8.4 配额周期边界

- `day`：按 `timezone` 的自然日
- `month`：按 `timezone` 的自然月
- `reset_at` 必须在 status 接口中返回

## 9. 非功能需求

| 类别 | 要求 |
|------|------|
| 部署 | Docker Compose 试用；Kubernetes Helm 生产 |
| 高可用 | 数据面无状态或共享状态（配额/限流用 Redis 等）；可水平扩展 |
| 安全 | 数据面与控制面鉴权分离；上游 api_key 加密存储；TLS 终止可在网关或入口 |
| 性能 | 代理路径额外 P99 延迟目标由实现阶段压测标定；文档承诺「流式首包不因计量阻塞」 |
| 数据保留 | 审计与用量明细默认 ≥ 90 天（可配置）；聚合可更长 |
| 配置 | 支持声明式导入（YAML）与 Admin API 双通道；控制台走 API |

## 10. 里程碑建议

| 阶段 | 范围 |
|------|------|
| M1 | 数据面 Chat + 单上游 OpenAI 兼容 + Key/App 鉴权 + 审计 |
| M2 | 逻辑模型 + DeepSeek/OpenAI + fallback + Embeddings + Models |
| M3 | Org 层、配额硬限制、QPS、出站白名单、Usage API、Prometheus |
| M4 | Admin API 完备 + 简易控制台 + Compose/Helm |

## 11. 开放问题（实现阶段决策，不阻 PRD）

1. Admin 鉴权具体采用静态 token、OIDC，还是 mTLS
2. 配额/限流后端：Redis 强一致 vs 本地近似 + 定期同步
3. 控制台技术栈与是否内嵌于网关同进程
4. 上游凭证 KMS / 本地加密密钥托管方式

## 12. 修订记录

| 版本 | 日期 | 说明 |
|------|------|------|
| V1.0 | 2026-07-18 | grilling 定稿转正式 PRD |
