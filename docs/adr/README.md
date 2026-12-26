# Architecture Decision Records

ADR 仅维护当前有效的决定、理由与代价，不保留旧方案正文、变更对照或已废弃状态。小型字段/超时参数留在设计文档，不为每项参数新增 ADR。

| ADR | 状态 | 当前用途 |
|---|---|---|
| [0001: DDD 四层架构](0001-ddd-four-layer.md) | Accepted | 分层、依赖倒置与 Fx 生命周期 |
| [0002: PostgreSQL 存储](0002-postgres-meta-store.md) | Accepted | 同库、pgx、显式 SQL migration 与存储职责 |
| [0003: 管理员身份、授权与在线会话](0003-admin-identity-and-session.md) | Accepted | 单角色、四范围、初始化、JWT + Redis 在线会话与失效 |
| [0004: 生命周期与治理语义](0004-resource-lifecycle-and-governance-contracts.md) | Accepted | 标识不复用、白名单、日/月计费；Org 为直属部门 |
| [0005: 授权、治理恢复与保留](0005-authority-and-recovery-boundaries.md) | Accepted | 唯一授权事实、故障拒绝、持久日志与明细保留 |
| [0006: Tenant、部门树与 Redis 会话](0006-tenant-hierarchy-and-redis-session.md) | Accepted | 当前租户边界、四 scope、直属治理、禁用传播与会话存储 |

## 文档职责与留存

- [CONTEXT](../../CONTEXT.md)：统一领域词义，不放实施步骤。
- [PRD](../prd/v1-prd.md)：当前产品范围、行为与验收要求；[架构](../architecture/v1-architecture.md)：模块边界、状态归属和关键流程。两者描述 V1 目标。当前已实现控制面认证与账号/角色/菜单管理，数据面、完整资源治理和控制台仍未完成。
- [核心模型](../design/backend-data-model.md)、[字典](../design/backend-table-dictionary.md)、[一致性契约](../design/backend-consistency.md)：分别维护 ER/需求覆盖、字段/约束、事务/故障/迁移协议。具体参数不在多份正文中复制。
- [Tenant/会话设计](../design/tenant-and-session-revision.md)：维护部门关系、会话协议、场景与恢复边界。
- `.scratch/` 的任务、评论和探索记录用于执行追踪，按仓库规则忽略；长期有效规则须落在上述可版本控制文档，不能只存在本地 ticket 或聊天中。执行进度以 tracker/代码为准，文档间须保持当前规则一致，不按文件修改时间静默覆盖冲突。
