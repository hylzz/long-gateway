# Long Gateway - Domain Glossary (Ubiquitous Language)

> 随领域设计确认逐步维护；实现决策及取舍另见 ADR。

## 术语表

| 术语 | 中文 | 含义 |
|------|------|------|
| Gateway | 网关 | 统一接入多模型的 AI 网关 |
| Data Plane | 数据面 | 代理 LLM 请求的流量面 |
| Control Plane | 控制面 | Admin/Usage 配置管理面 |
| Tenant | 租户 | 独立客户/企业，是安全隔离边界；一个租户可有多个组织/部门 |
| Org | 组织/部门 | 属于一个 Tenant，支持同租户内的父子层级；不是租户本身 |
| App | 应用 | 归属 Org 的调用方实体 |
| Key | 密钥 | App 用于鉴权的 Bearer Key |
| Upstream | 上游 | 真实 LLM 提供方 |
| LogicalModel | 逻辑模型 | 对外暴露的模型别名，可 fallback 到多个上游 |
| AdminUser | 管理员账号 | 使用控制面的人类身份；V1 一个账号只有一个角色，非平台账号只属于一个 Tenant 和一个 Org |
| Role | 角色 | 一组控制面操作权限及其数据范围类别；由平台管理员统一维护，同类别子角色可继承父角色权限 |
| Menu | 导航菜单 | 全局导航定义，角色菜单沿同 scope 父角色继承；隐藏作用于整个导航子树，但不授予或撤销 API 权限 |
| Platform Admin | 平台管理员 | 不归属于某个 Tenant/Org、可按权限跨 Tenant 管理的平台身份 |
| Tenant Admin | 租户管理员 | 归属单一部门，但可按权限管理本 Tenant 的全部部门和资源 |
| Org Admin | 组织管理员 | 可按权限管理所属部门及其子部门，不可访问兄弟部门或其他 Tenant |
| App Owner | 应用负责人 | 只能管理被授权 App 的管理员；V1 可负责同一 Org 内多个 App |
| Admin Session | 管理员会话 | 一次登录产生、可撤销且具有绝对有效期的登录状态；续签不会无限延长该会话 |
| Egress Allowlist | 出站白名单 | Org/App 对可用上游的限制集合；未设置不增加该层限制，空集合禁止全部，两层均未设置时走平台默认策略 |
| Raw Tokens | 原始 Token | 模型调用实际报告或网关估算的 Token 数量，不包含模型权重折算 |
| Billable Tokens | 计费 Token | 单请求原始 Token 总量乘模型权重后向上取整的额度占用单位，不代表货币账单 |
| Quota Policy | 配额策略 | Org 或 App 的周期性计费 Token 上限；日与月可并存，须同时满足 |
