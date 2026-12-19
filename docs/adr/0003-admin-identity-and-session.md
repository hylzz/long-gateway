# ADR-0003: 管理员身份、授权与在线会话

Date: 2026-12-20
Status: Accepted

## Context

控制面需要明确管理员归属、可管理的数据范围及在线凭证失效行为。账号归属与管理范围必须独立表达；多实例下的登出、改密和禁用不能仅依赖 JWT 到期或本地缓存。

## Decision

- V1 单账号单角色。非平台账号固定属于一个 Tenant 和一个 Org；平台账号两归属为空。一个 App 负责人可负责本部门内多个 App，不支持多部门成员或身份切换。
- 数据范围为 platform/tenant/org/app：平台按权限跨 Tenant，Tenant 管理员覆盖本客户，Org 管理员覆盖本部门子树，App 负责人仅覆盖本部门内显式绑定的 App。所有范围仍须 API 权限。
- 角色由平台统一维护。Tenant/Org 管理者只能在自身范围委派不超自身权限的可委派角色；Org 不可授予 tenant/platform。子角色只继承同 scope 父角色的 API 权限，不改变账号归属或负责人绑定。
- 首次管理员密码必须显式安全注入，不设默认值、不打印凭证。初始化并发幂等，重启不重置已有密码或复活被禁用/删除的账号。
- JWT 绑定 Redis 在线会话 sid/jti；PG 在线确认当前账号、归属、credential_version、session_epoch 和授权版本。会话缺失/过期返回 401，PG/Redis 不可用或状态不可信返回 503，不降级为纯 JWT 放行。
- 登出撤销当前 sid；改密、禁用和软删除在 PG 递增凭证版本，即使 Redis 清理失败也拒绝旧凭证。续签有绝对截止，不能重建已撤销 sid。
- Redis 回退恢复可能复现已删除会话，必须先关闭管理认证，在 PG 推进 session_epoch 并核验各实例后再开放。

## Rationale and Consequences

- 单角色、单部门归属避免身份切换和权限合并歧义；四类范围满足客户内分权，不引入多部门成员表。
- 统一角色维护与受控委派减少授权入口；菜单仅影响导航，不能代替 API 授权。角色/API 关系及 Casbin 派生规则见 [ADR-0005](0005-authority-and-recovery-boundaries.md)。
- Redis 会话可丢失，接受故障后重新登录；PG 保存持久账号与失效版本，避免撤销仅依赖可能回退的 Redis。管理请求增加在线依赖，优先保证撤权正确性。
- 已通过验证的在途请求不承诺回溯撤销；写用例须在提交前复查。具体并发、续签参数和恢复门禁见[一致性契约](../design/backend-consistency.md)与[会话设计](../design/tenant-and-session-revision.md)。
