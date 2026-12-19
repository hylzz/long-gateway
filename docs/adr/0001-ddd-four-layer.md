# ADR-0001: DDD 四层架构选型

Date: 2026-08-02
Status: Accepted

## Context

long-gateway 需要同时承载数据面（高 QPS 代理）与控制面（Admin/Usage CRUD），且后续业务聚合（账号权限、配额、限流、审计）会增量加入。若用传统 MVC 三层，业务逻辑会散落在 controller/service/dao，难以独立测试，且两平面代码边界易模糊。

## Decision

采用 DDD 四层架构（Interface / Application / Domain / Infrastructure），对齐 `/ddd-go-architecture` skill：

- **Domain 层零框架依赖**：不 import gin/mongo/redis，只依赖 Go 标准库与自身领域代码。
- **依赖倒置**：Repository 接口在 Domain 层定义，Infrastructure 层实现。
- **Application 薄层**：只编排（取-调-存-发），业务 if/else 属于 Domain。
- **Interface 层协议转换**：handler 只做 DTO 转换、校验、统一响应封装。

依赖注入使用 uber-go/fx，由 `fx.App` 统一管理生命周期与优雅关闭。

## Consequences

- 正向：领域逻辑可独立测试；两平面路由分组独立装配；后续聚合增量落位清晰。
- 负向：初期样板代码多于直接 gin+dao；团队需熟悉 DDD 与 fx。
