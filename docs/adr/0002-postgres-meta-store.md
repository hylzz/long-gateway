# ADR-0002: Meta / Usage / Audit 使用 PostgreSQL

Date: 2026-12-19
Status: Accepted

## Context

账号授权、Tenant/部门/App 归属、配额和审计包含关系约束与事务要求。V1 需要统一的持久事实库，以支持范围化查询、引用完整性及故障恢复。

## Decision

- Meta、Usage、Audit 使用 **PostgreSQL**（V1 同库分表/分 schema）。
- 驱动使用 `pgx/v5` 连接池（`pgxpool`），不引入 GORM。
- Domain 层不 import `pgx`；PO 与 converter 留在 Infrastructure。
- 不使用 AutoMigrate；业务聚合落地时用显式 SQL migration。
- Redis 保存 QPS/配额热状态，并按 ADR-0006 承载在线登录会话；不是账号或计量事实库。
- Casbin 从 PostgreSQL 角色/API 权限关系只读派生，不另建独立 casbin_rule（见 [ADR-0005](0005-authority-and-recovery-boundaries.md)）。

## Consequences

- 正向：与 `docs/architecture/v1-architecture.md` §6 一致；SQL 显式约束 `tenant_id` 及部门/App 范围更直观；Compose/Helm 依赖更常见。
- 负向：需要显式维护 schema/migration、数据映射及事务实现；不用 ORM 自动同步表结构。
