# ADR-0002: Meta / Usage / Audit 使用 PostgreSQL

Date: 2026-12-19
Status: Accepted

## Context

V1 架构文档已将 Meta DB、Usage、Audit 定为同一 PostgreSQL。骨架阶段曾改用 MongoDB（文档模型、免 migration），但尚未有业务聚合落地。账号权限、配额、审计都是强关系数据，且本机/生产更常见 PG。继续用 Mongo 会与架构文档分叉，后续 Casbin、租户隔离、用量查询也要再迁一次。

## Decision

- Meta、Usage、Audit 使用 **PostgreSQL**（V1 同库分表/分 schema）。
- 驱动使用 `pgx/v5` 连接池（`pgxpool`），不引入 GORM。
- Domain 层不 import `pgx`；PO 与 converter 留在 Infrastructure。
- 不使用 AutoMigrate；业务聚合落地时用显式 SQL migration。
- Redis 仍专责 QPS / 配额热计数，与本决策无关。
- Casbin adapter 使用 PostgreSQL 实现，不再使用 mongo-adapter。

## Consequences

- 正向：与 `docs/architecture/v1-architecture.md` §6 一致；SQL 过滤 `org_id` 更直观；Compose/Helm 依赖更常见。
- 负向：需要维护 schema/migration；骨架阶段仍无表，只提供连接池。
