# Long Gateway - Domain Glossary (Ubiquitous Language)

> 占位文件，后续通过 `/domain-modeling` skill 随业务聚合落地逐步填充。

## 术语表

| 术语 | 中文 | 含义 |
|------|------|------|
| Gateway | 网关 | 统一接入多模型的 AI 网关 |
| Data Plane | 数据面 | 代理 LLM 请求的流量面 |
| Control Plane | 控制面 | Admin/Usage 配置管理面 |
| Org | 组织 | 租户隔离的最顶层单位 |
| App | 应用 | 归属 Org 的调用方实体 |
| Key | 密钥 | App 用于鉴权的 Bearer Key |
| Upstream | 上游 | 真实 LLM 提供方 |
| LogicalModel | 逻辑模型 | 对外暴露的模型别名，可 fallback 到多个上游 |
