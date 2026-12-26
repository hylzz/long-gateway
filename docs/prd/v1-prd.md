# Long Gateway — V1 产品需求文档（PRD）

> 本文为当前 V1 目标与接口设计。控制面登录、账号、角色/API 授权和菜单 API 已按[开发文档](../development.md)落地；数据面、Tenant/Org/App/Key/上游/配额、Usage 与 Web 控制台仍未实现。业务决定见 [ADR 索引](../adr/README.md)，字段、恢复和迁移协议见[后端模型](../design/backend-data-model.md)。

| 属性 | 值 |
|------|-----|
| 状态 | 已定稿 |
| 版本 | V1.1 |
| 首版日期 | 2026-07-18 |
| 最近修订 | 2026-12-20 |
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
| Fallback | 主调用在允许切备的失败条件下尝试已授权备用；流已向客户端输出后不切备，调用方可感知延迟增加 |
| 配额一致性 | 同一计费口径和周期内，Usage 与配额可对账；余量还扣除在途预留，读模型延迟不能导致重复放行，故障不得显示虚假满额 |
| 出站控制 | 未在白名单的上游调用 100% 被拒绝 |
| 可部署性 | `docker compose up` 可本地试用；Helm chart 可部署到 K8s 并刮取指标 |

### 3.3 明确非目标（V1 不做）

1. 供应商原生协议透传 / 双模 API
2. 按内容智能选模型
3. 加权多上游分流（只做主备 fallback）
4. Key 级 Token 配额
5. 提示词脱敏、内容审核、注入检测
6. 多模态（图像/音频）、Assistants 等非 Chat/Embeddings API
7. SaaS 商业托管服务（不排除 V1 Tenant 数据隔离）、控制面与数据面分离
8. 完整 OpenTelemetry 分布式追踪
9. 控制台审批流、复杂账单/发票
10. MCP / Agent 工具流量治理

### 3.4 V1.5 候补

规则脱敏与内容审核、加权路由、OTel、更多供应商深适配、更丰富告警与导出。

## 4. 用户与角色

| 角色 | 说明 | 典型操作 |
|------|------|----------|
| 平台管理员 | 全局运维 | 创建 Tenant/Org、登记上游、全局策略、调高配额 |
| Tenant 管理员 | 客户/企业负责人 | 管理本 Tenant 全部部门与资源 |
| Org 管理员 | 部门及子树负责人 | 管理 App、Org 配额、出站白名单 |
| App 负责人 | 业务系统负责人 | 管理 Key、查看用量与审计 |
| 调用方应用 | 机器身份 | 使用 Key 调用数据面 API |

## 5. 领域对象

| 对象 | 说明 |
|------|------|
| Tenant | 客户/企业，安全隔离边界 |
| Organization（Org） | Tenant 内父子部门；拥有直属预算与出站策略 |
| Application（App） | 业务应用；用量归属主维度；拥有 App 级配额与出站绑定 |
| API Key | 挂在 App 下；仅鉴权与轮换/吊销；不做 Token 配额 |
| Upstream | 上游供应商实例（类型、endpoint、凭证、超时等） |
| Logical Model | 逻辑模型别名；映射主/备上游与上游真实 model 名 |
| Quota Policy | Org/App 的 Token 配额（周期、额度） |
| Usage Record | 单请求计量明细，查询时聚合；不预建永久汇总表 |
| Audit Log | 单次调用审计（身份、模型、上游、Token、结果） |

### 5.1 身份层级

```
Tenant
 └── Organization（可有父子部门）
      └── Application
           └── API Key (1..n)
```

请求鉴权路径：`API Key → App → Org → Tenant`，所有计量与配额按 App 累计，同时占用直属 Org 配额，不逐祖先扣额。

### 5.2 管理身份与数据范围

非平台账号固定属于一个 Tenant、一个 Org，V1 单账号单角色；平台账号无 Tenant/Org 归属。归属部门不等于管理范围：

| scope | 有 API 权限时可管理的数据范围 |
|---|---|
| platform | 跨 Tenant；全局 Upstream/LogicalModel 的管理仅限平台身份 |
| tenant | 本 Tenant 全部部门和资源 |
| org | 本部门及其子树，不含兄弟部门或其他 Tenant |
| app | 本部门内显式绑定的 App，可绑定多个，不因部门父子关系扩张 |

角色由平台统一维护，只在同 scope 内继承 API 权限。Tenant/Org 管理者仅能在自身范围委派不超自身权限的可委派角色；Org 不得授予 tenant/platform。菜单只影响导航，不能代替后端 API 授权。

列表、详情、聚合和写操作都必须执行同一范围约束；客户端 tenant_id/org_id 仅可缩小范围。Org 子树用量报表不代表祖先共享预算。具体授权事务与 403/404 边界见[一致性契约 §1](../design/backend-consistency.md#1-身份授权与变更边界)。

### 5.3 生命周期与层级边界

- Tenant/Org/App/LogicalModel 仅禁用，管理员软删，Key 仅吊销；稳定 slug、逻辑名、用户名不复用。Upstream 无模型及白名单引用后才可硬删，历史身份/名称/权重保留快照。
- Tenant 禁用阻断全部客户新模型调用；任一祖先 Org 禁用阻断子树。不批量改子状态；恢复不覆盖子节点自身状态、不清配额、不复活 Key。已启动的调用不承诺回溯中止；具备当前权限的管理员仍可受控恢复资源。
- 工程兼容基线保留 Tenant/Org name、slug 的全局唯一和 App slug 的 Org 内唯一，不因层级自动放宽。允许多个根部门；V1 不开放改父节点、跨 Tenant 移动或账号调部门 API。完整字段约束以[字典](../design/backend-table-dictionary.md)为准。

## 6. 功能需求

### 6.1 数据面 — OpenAI 兼容代理

#### F-D01 Chat Completions

- 路径：`POST /v1/chat/completions`
- 支持 `stream=false` 与 `stream=true`（SSE）
- 请求/响应字段以 OpenAI Chat Completions 为准；网关透传业务可识别字段，必要时做上游方言翻译
- 响应中的 `model` 建议回写**逻辑模型名**（便于客户端一致）；上游原始名写入审计

#### F-D02 Embeddings

- 路径：`POST /v1/embeddings`
- Token 计量计入同一套 Org/App 配额（按模型权重折算，不是货币单价，见 8.3）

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

- 仅 App 与其直属 Org 配置 `allowed_upstream_ids`；不继承 Tenant 或祖先部门白名单
- 生效规则：请求最终选中的上游必须 ∈（App 白名单 ∩ Org 白名单）
  - 若某层未配置白名单，视为该层「不额外限制」（仍受另一层约束）
  - `[]` 表示明确拒绝全部，不等同于未配置
  - 两层均未配置走平台默认策略，生产默认拒绝；开发必须显式配置才能放开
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
| Org | 是 | 日 / 月（可并存，分别检查且全部满足） |
| App | 是 | 日 / 月 |
| Key | 否 | — |

- 超额：`429` + `quota_exceeded`，body 标明是 org 还是 app
- 只检查直属 Org 与 App 日/月最多四预算，不加入 Tenant 或祖先部门配额；父部门额度耗尽不影响子部门
- 管理员在授权范围可通过 Admin API / 控制台调高配额；操作写审计

#### F-D10 轻度 QPS 限流

- 默认按 App 维度 QPS（可配置）
- 可选全局限流（保护网关进程）
- 触发：`429` + `rate_limited`
- 与配额错误码区分，便于客户端与监控分流

### 6.3 控制面 — Admin API 与控制台

#### F-C01 Admin API

管理：Tenant、部门树、App、Key、Upstream、LogicalModel、Quota、出站白名单，以及管理员账号、角色/API 权限和菜单。

- 鉴权与数据面 Key 分离：JWT + Redis 在线会话 + RBAC + 数据范围。PG 保存当前账号、凭证/授权版本及登录代际；不建 PG 会话表，不维护独立可写 Casbin 策略。
- 登录、profile、登出、有界临期续签、改密与首次强制改密；登出撤销当前会话，改密/禁用/删除通过 PG 凭证版本使旧会话失效，即使 Redis 清理失败也不得接受旧凭证。
- 会话缺失/过期返回 401；Redis/PG 不可用或无法确认当前安全状态返回 503，不降级为纯 JWT 放行。可能恢复旧 sid 时先关闭管理认证、推进 PG session_epoch，再恢复服务。
- bootstrap 首次密码显式注入，不设默认值、不打印凭证；并发幂等，重启不重置密码、不复活已禁用/删除的账号。不得删除、禁用或降权最后一个可用平台管理员。

具体取舍见 [ADR-0005](../adr/0005-authority-and-recovery-boundaries.md)、[ADR-0006](../adr/0006-tenant-hierarchy-and-redis-session.md)；参数与并发协议只在[一致性契约](../design/backend-consistency.md)维护。

#### F-C02 Web 控制台（薄）

必做页面/能力：

1. 登录（对接 Admin 凭证）
2. Tenant / 部门树 / App 列表与详情（按当前管理范围）
3. Key 创建 / 轮换 / 吊销（密钥明文仅创建时展示一次）
4. 逻辑模型列表与主备配置（只读+基础编辑）
5. 用量看板（按 Org/App/模型/时间）
6. 配额余量与调高配额
7. 审计日志查询（筛选：时间、Tenant/Org/App、模型、状态码）

账号/角色/菜单 API 能力在 F-C01 与 §7.3.7 留存，对应后端接口已实现；相应前端页面尚未交付，按独立前端计划落实，不额外扩大薄控制台必做页面范围。

不做：审批流、发票、复杂 BI。

### 6.4 用量与可观测

#### F-O01 Usage API

- 聚合查询：维度 Tenant / Org / App / logical_model / 时间粒度（hour/day）
- 字段含：request_count、prompt_tokens、completion_tokens、total_tokens、billable_tokens、error_count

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

每条请求至少包含（身份字段只填已验证的值，未认证失败不得伪造 Tenant/Org）：

`request_id, timestamp, tenant_id, org_id, app_id, key_id(脱敏), logical_model, upstream_id, upstream_model, stream, status_code, error_code, prompt_tokens, completion_tokens, latency_ms, fallback_used`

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

#### 7.3.0 Tenants（接口设计）

`POST /admin/v1/tenants` 创建客户（仅平台）；`GET /admin/v1/tenants`、`GET /admin/v1/tenants/{tenant_id}` 查询授权范围；`PATCH /admin/v1/tenants/{tenant_id}` 更新 name/status（须相应 API 权限和范围）。不开放 Tenant DELETE，slug 不可变。创建字段 name/slug 必填且全局唯一，status 默认 active；Tenant 暂无 metadata 字段，与字典保持一致。

#### 7.3.1 Organizations

**`POST /admin/v1/orgs`**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| tenant_id | string | 是 | 已授权 Tenant；创建后不可变 |
| parent_id | string / null | 否 | 同 Tenant 父部门，null 为根；创建后不可变 |
| name | string | 是 | 全局唯一显示名 |
| slug | string | 是 | URL 友好唯一标识 |
| status | string | 否 | `active` \| `disabled`，默认 active |
| allowed_upstream_ids | string[] / null | 否 | null 不额外限制，[] 拒绝全部；两层未设走平台默认（生产拒绝） |
| metadata | object | 否 | 扩展标签 |

**Response**：`201` + Org 对象（含 `id`, `created_at`, …）

**`GET /admin/v1/orgs`** — 授权范围内分页列表：`page`, `page_size`, `q`；tenant_id/parent_id 过滤不得扩大权限

**`GET /admin/v1/orgs/{org_id}`**  
**`PATCH /admin/v1/orgs/{org_id}`** — 可更新 name/status/allowed_upstream_ids/metadata  
**`DELETE /admin/v1/orgs/{org_id}`** — V1 不提供业务删除，改用 PATCH `status=disabled`；slug 不复用

#### 7.3.2 Applications

**`POST /admin/v1/orgs/{org_id}/apps`**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| name | string | 是 | |
| slug | string | 是 | Org 内唯一 |
| status | string | 否 | `active` \| `disabled` |
| allowed_upstream_ids | string[] / null | 否 | 与 Org 的 null/空集合语义一致，生效取交集 |
| qps_limit | integer / null | 否 | null 使用全局默认，0 明确拒绝，正数为 App 限额 |
| metadata | object | 否 | |

**`GET /admin/v1/orgs/{org_id}/apps`** — 仅列该直属部门的 App，不隐式汇总子部门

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
| default_headers | object | 否 | 有界非敏感额外头；认证/逐跳头拒绝，凭证走加密字段 |

**`GET /admin/v1/upstreams`** — 列表不返回完整 api_key  
**`GET /admin/v1/upstreams/{id}`** — 默认脱敏  
**`PATCH /admin/v1/upstreams/{id}`**  
**`DELETE /admin/v1/upstreams/{id}`** — 若被逻辑模型或出站白名单引用则拒绝 `409` + `upstream_in_use`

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
**`DELETE /admin/v1/logical-models/{id}`** — V1 不提供业务硬删除；使用 PATCH `status=disabled`，逻辑名不复用

#### 7.3.6 Quotas

**`PUT /admin/v1/orgs/{org_id}/quotas`**

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| period | string | 是 | `day` \| `month` |
| limit_tokens | integer | 是 | 周期内计费 billable_tokens 上限（原始 Token 分开保存） |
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

上例仅演示一个周期、无在途预留的情况；used_tokens/remaining_tokens 单位为计费 Token。并存日/月时须明确目标周期、展示 reserved 以及真实 reset_at，不得把 remaining 简化为 limit-used 后忽略预留。具体 period 查询参数和字段契约为[一致性设计 §5](../design/backend-consistency.md#5-查询与保留)中的工程基线，由对应 ticket 实现验收，不宣称当前 API 已发布。

#### 7.3.7 管理员、角色与菜单

长期保留控制面能力边界，不把产品要求只留在忽略的本地任务中：

| 入口 | 能力 |
|---|---|
| `POST /admin/v1/auth/login`、`POST /admin/v1/auth/logout` | 登录/撤销当前会话 |
| `GET /admin/v1/auth/profile`、`PUT /admin/v1/auth/password` | 当前在线身份、改密 |
| `/admin/v1/admin-users` | 账号创建/列表/详情/修改/禁用/软删除 |
| `/admin/v1/roles`、`/admin/v1/roles/{id}/permissions`、`GET /admin/v1/apis` | 角色、同 scope 继承与 API 权限分配/目录 |
| `/admin/v1/menus`、`/admin/v1/roles/{id}/menus`、`GET /admin/v1/menus/current` | 菜单树及导航权限，与 API 授权独立 |

菜单隐藏作用于整个导航子树，但不撤销 API 权限；未授权祖先只作无路由的导航容器。默认导航为“系统管理”下的账号管理、角色管理、菜单管理，不预设未实现业务页。角色菜单沿同 scope 父角色继承，账号仍为单角色。当前 HTTP 契约、续签响应头与实现上限见[开发文档](../development.md)，菜单种子不随启动覆盖人工修改。

### 7.4 Usage API

**`GET /admin/v1/usage`**

| Query | 类型 | 必填 | 说明 |
|-------|------|------|------|
| tenant_id | string | 否 | 仅缩小已授权租户范围；平台可跨租户过滤 |
| org_id | string | 否 | 仅缩小授权部门范围 |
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
      "tenant_id": "tenant_xxx",
      "org_id": "org_xxx",
      "app_id": "app_yyy",
      "logical_model": "chat-default",
      "request_count": 120,
      "prompt_tokens": 40000,
      "completion_tokens": 12000,
      "total_tokens": 52000,
      "billable_tokens": 52000,
      "error_count": 3
    }
  ]
}
```

查询使用有界时间窗口与稳定分页，返回实际明细覆盖范围及估算/临时计量标记；默认 90 天保留不是永久完整报表承诺。具体上限见一致性契约 §5。

**`GET /admin/v1/audit-logs`**

| Query | 说明 |
|-------|------|
| tenant_id / org_id / app_id / logical_model | 仅缩小当前授权范围的过滤 |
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
| 403 | `app_disabled` / `org_disabled` / `tenant_disabled` | App、直属/祖先部门或租户禁用（接口设计） |
| 404 | `not_found` | Admin 资源不存在 |
| 409 | `conflict` | slug 冲突等 |
| 409 | `upstream_in_use` | 删除仍被引用的上游 |
| 429 | `quota_exceeded` | Token 配额用尽 |
| 503 | `governance_unavailable` | 治理依赖故障或热状态不可信（不是额度用尽） |
| 429 | `rate_limited` | QPS 限流 |
| 502 | `upstream_error` | 上游返回无法转换的错误 |
| 503 | `upstream_unavailable` | 主备均不可用 |
| 504 | `upstream_timeout` | 上游超时（主备皆超时或无备） |
| 500 | `internal_error` | 网关内部错误 |

管理认证依赖故障返回 503，与无效凭证的 401 区分。账号切片已固化 `invalid_admin_token`、`admin_auth_unavailable`、`password_change_required`、`admin_permission_denied`、`admin_resource_not_found`、`admin_resource_conflict`、`admin_login_busy`；它们不冒充额度用尽或数据面 Key 无效。

流式场景：若响应头已发送后失败，通过 SSE 错误 chunk 或直接断连；审计记 `status_code`/`error_code`。客户端应依赖 `X-Request-Id` 排查。

## 8. 关键业务规则

### 8.1 配额判定顺序

单次请求放行前（非流式）/ 流式开始前：

1. 鉴权与 Tenant/祖先部门/直属 Org/App/Key 状态
2. 解析逻辑模型与 modality
3. 出站白名单（按 primary；若将 fallback，fallback 上游也必须通过白名单，否则该备不可用）
4. QPS 限流
5. Token 配额：检查直属 Org 与 App 日/月全部余量（V1 允许「预留估算」见 8.2）
6. 转发上游；失败则按规则 fallback
7. 所有实际尝试合计后按请求权重取整入账；多退少补预留；未知消费保守保留并标记，不伪装零用量

### 8.2 流式与预扣（V1）

- 流式开始前：按 `max_tokens`（若无则用逻辑模型或全局默认估算上限）做**软预留**，防止并发击穿配额
- 流结束后：按实际 usage 结算；仅释放可确认的预留差额。PG 执行/预留/Usage 事实先持久化，Redis 是可重建热状态，不承诺跨存储事务
- 若实际超出预留导致超配额：本次已产生的 token 仍记账；后续请求 429（V1 不回溯中断已结束流）

### 8.3 Token 权重

- `logical_model.token_weight` 用于异价模型折算：`billable_tokens = ceil(单请求全部实际尝试的 raw_total_tokens 合计 * token_weight_snapshot)`
- 配额扣减使用 `billable_tokens`
- Usage API 同时返回 `total_tokens`（原始）与 `billable_tokens`（计费）；历史使用请求期权重快照，不能以当前模型权重回算

### 8.4 配额周期边界

- `day`：按 `timezone` 的自然日
- `month`：按 `timezone` 的自然月
- Org/App 日/月策略可并存，所有有效预算均需满足；`reset_at` 必须在 status 接口中返回
- 提额不清零；时区变更在旧时区下一周期边界生效，首个过渡桶见一致性契约

## 9. 非功能需求

| 类别 | 要求 |
|------|------|
| 部署 | Docker Compose 试用；Kubernetes Helm 生产 |
| 高可用 | 数据面无状态或共享状态（配额/限流用 Redis 等）；可水平扩展 |
| 安全 | 数据面与控制面鉴权分离；上游 api_key 加密存储；TLS 终止可在网关或入口 |
| 性能 | 代理路径额外 P99 延迟由实现阶段压测标定；首包包含持久放行日志开销，流内不逐 Token 同步落库 |
| 数据保留 | Usage、请求审计、管理事件默认 90 天（可延长）；活跃/未结算/待恢复豁免；V1 直接聚合明细，不保证永久汇总 |
| 配置 | 支持声明式导入（YAML）与 Admin API 双通道；控制台走 API |

## 10. 里程碑建议

| 阶段 | 范围 |
|------|------|
| M1 | 控制面登录/权限与 Tenant/Org 最小身份先行，再交付 Chat + 单上游 OpenAI 兼容 + Key/App 鉴权 + 审计 |
| M2 | 逻辑模型 + DeepSeek/OpenAI + fallback + Embeddings + Models |
| M3 | 直属 Org/App 配额硬限制、QPS、出站白名单、Usage API、Prometheus |
| M4 | Admin API 完备 + 简易控制台 + Compose/Helm |

## 11. 实现决策与待验证项

已决定的 JWT/Redis、授权事实源和治理故障边界见 ADR-0005/0006，不再列为开放问题。尚需实现阶段落定/验证：

1. 控制台技术栈及静态资源是否内嵌；不改变前后端 API 边界。
2. 上游凭证的外部密钥托管/轮换方式；不改变加密存储要求。
3. 控制面续签、分页和菜单/角色树上限已在实现中固化，见开发文档；数据面 PG/Redis 故障恢复及按 Org 短锁的容量上限仍待验证。Redis 回退时推进 `session_epoch` 的命令已提供，自动故障转移的运维联动仍待交付验证。

里程碑为交付分组，不表示当前代码已完成这些功能。M1 中的控制面登录/权限已落地；Tenant/Org 最小身份表已建，但 Tenant/Org CRUD、Chat、Key/App 鉴权与调用审计尚未交付。

## 12. 维护入口

[领域词义](../../CONTEXT.md)、[架构](../architecture/v1-architecture.md)、[ADR 职责](../adr/README.md)、[模型/ER](../design/backend-data-model.md)、[字段字典](../design/backend-table-dictionary.md)、[一致性/恢复/迁移](../design/backend-consistency.md)、[Tenant/会话设计](../design/tenant-and-session-revision.md)。各文档仅维护当前方案，字段和工程参数通过引用保持一致。
