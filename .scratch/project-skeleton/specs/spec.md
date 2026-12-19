Status: ready-for-agent

# Spec: 项目骨架搭建（DDD 四层 + 最小集基础设施）

## Problem Statement

long-gateway 仓库当前只有 docs（PRD、架构文档、AGENTS.md），没有任何 Go 代码。
团队需要先把项目骨架搭起来，让后续每个业务聚合（账号权限、数据面代理、配额等）都能在统一的四层架构上增量开发，而不是每个 feature 自己拼一套启动与基础设施配置。

## Solution

参考 gin-vue-admin 的启动链路与基础设施代码（配置加载、日志、DB/Redis、路由、中间件、优雅关闭），按 `/ddd-go-architecture` 的 DDD 四层架构搭建最小集骨架。
最小集只包含"跑起来一个 HTTP 服务"所需的基础设施，不含任何业务聚合；业务聚合由后续 spec 增量加入。

## User Stories

1. 作为开发者，我想 `go run cmd/gateway/main.go` 能启动一个 HTTP 服务，以便本地验证骨架是否就绪
2. 作为开发者，我想有一个 `GET /health` 端点返回 200，以便 Docker/K8s 做存活探测
3. 作为开发者，我想配置通过 `configs/config.yaml` + 环境变量加载，以便不同环境（本地/Compose/Helm）切换配置
4. 作为开发者，我想配置文件变更能热重载，以便调试时无需重启
5. 作为开发者，我想日志用 zap 结构化输出并带 request_id，以便排障时关联单次请求
6. 作为开发者，我想日志带 node/app_id/env 静态字段，以便多实例环境下区分来源
7. 作为开发者，我想 DB（MongoDB）连接在启动时初始化并支持连接池配置，以便后续 Repository 实现直接使用
8. 作为开发者，我想 Redis 连接在启动时初始化（可选，配置开关），以便后续限流/配额使用
9. 作为开发者，我想数据面 `/v1/*` 与控制面 `/admin/v1/*` 路由分组独立装配，以便两平面分别挂不同中间件链
10. 作为开发者，我想有一个统一的错误响应 envelope（`{ "error": { code, message, request_id } }`），以便客户端统一处理错误
11. 作为开发者，我想有 CORS 中间件支持三模式（全放行/白名单/严格白名单），以便控制台前端跨域调用
12. 作为开发者，我想有 RequestMeta 中间件注入 request_id，以便日志/审计/指标关联
13. 作为开发者，我想有 Recovery 中间件捕获 panic 返回 500，以便单请求异常不拖垮进程
14. 作为开发者，我想 HTTP 服务支持优雅关闭（收到信号先停止接收新连接、等待在途请求），以便部署滚动更新不断流
15. 作为开发者，我想四层目录结构就位（interfaces/application/domain/infrastructure），以便后续 feature 直接落位
16. 作为开发者，我想 Domain 层零框架依赖（不 import gin/mongo/redis），以便领域逻辑可独立测试
17. 作为开发者，我想有一个 `Makefile` 提供 `make run`/`make test`/`make lint`，以便统一开发入口
18. 作为开发者，我想有 `docker-compose.yml` 起 mongodb+redis 供本地开发，以便无需手装依赖
19. 作为开发者，我想有 `.example.env` 和 `configs/config.example.yaml`，以便新成员快速上手
20. 作为开发者，我想 `go build ./...` 全绿，以便确认骨架无编译错误

## Implementation Decisions

### 目录结构（DDD 四层）

采用 `/ddd-go-architecture` 推荐布局，最小集只放骨架空包 + 基础设施：

- `cmd/gateway/main.go` - 入口，构建 fx.App 装配依赖并启动
- `internal/interfaces/http/` - 接口层：router、middleware、handler（含 health/ping 示例）
- `internal/application/` - 应用层：用例骨架（最小集可为空包，用例通过 `fx.Provide` 注册）
- `internal/domain/` - 领域层：最小集放 `shared/` 值对象（如基础模型混入的领域版），不含业务聚合
- `internal/infrastructure/` - 基础设施层：`config/`、`logger/`、`persistence/mongo/`、`cache/redis/`、`server/`
- `config/` - 配置结构体定义（每个配置项一个文件，照搬 gva 风格）
- `configs/config.yaml` - 主配置文件
- `CONTEXT.md` - 领域术语表（最小集先放占位，后续 `/domain-modeling` 填充）
- `docs/adr/` - ADR 目录（骨架阶段先建目录）
- `Makefile`、`docker-compose.yml`、`.example.env`

### 依赖注入方式

使用 [uber-go/fx](https://github.com/uber-go/fx) 作为依赖注入框架，在 `cmd/gateway/main.go` 通过 `fx.New` + `fx.Invoke` 装配整个应用对象图：

config -> logger -> mongo -> redis -> repositories -> app services -> router -> server。

- 每个基础设施/业务模块提供一个 `fx.Provide` 模块函数，返回构造好的实例作为 fx 可注入的构造函数（如 `config.New`、`logger.New`、`mongo.New`、`redis.New`、`server.New`）
- 组件之间通过构造函数参数声明依赖，由 fx 自动解析拓扑顺序（不再手写顺序链）
- 生命周期由 fx.App 统一管理：`fx.Lifecycle` hook 负责启动 HTTP server 与优雅关闭（SIGTERM/SIGINT 监听、在途请求超时、DB/Redis 连接关闭）
- Application 层用 `fx.Provide` 注册用例，Infrastructure 层用 `fx.Provide` 注册 Repository 实现；接口层 handler 在 `fx.Invoke` 阶段挂载路由
- 不使用全局单例（不照搬 gva `global.GVA_*`），依赖通过构造函数参数流动，`app.Container` 退化为 fx 模块聚合

### 配置加载（参考 gva `core/viper.go`）

- 用 viper 加载 `configs/config.yaml`
- 配置路径优先级：`-c` 命令行参数 > `LGW_CONFIG` 环境变量 > 默认 `configs/config.yaml`
- 用 fsnotify 支持热重载
- 配置结构体拆分文件（`config/system.go`、`config/jwt.go`、`config/zap.go`、`config/redis.go`、`config/pg.go`、`config/cors.go`、`config/app.go`）

### 日志（参考 gva `core/zap.go`）

- zap 结构化日志
- 带 node/app_id/env 静态字段（来自 `config/app.go`）
- 多 level core（按 config 配置输出到 stdout/文件）
- `zap.ReplaceGlobals` 便于全局使用
- RequestMeta 中间件用 `context` 传递 request_id，日志从 context 取

### DB / Redis

- MongoDB via official mongo-driver（连接池配置在 client options；Document 模型替代表结构）
- Redis via go-redis/v9（支持单机+集群开关）
- Redis 通过 `system.use-redis` 开关控制，关闭时骨架仍可启动（后续限流/配额依赖它）
- 持久化对象（Document）在 Infrastructure 层定义，与 Domain 实体用 converter 转换；Domain 层不 import mongo-driver
- 不使用 AutoMigrate；集合结构由文档自然演进，索引通过显式 `CreateOne`/`CreateMany` 在启动时按需创建（见各业务 spec 的索引决策）

### 路由装配（参考 gva `initialize/router.go`）

- gin.New() + Recovery + RequestMeta + AccessLog
- 数据面组 `/v1/*`：骨架阶段只挂 `GET /health`
- 控制面组 `/admin/v1/*`：骨架阶段只挂 `GET /ping`（无需鉴权，验证分组就位）
- CORS 中间件挂在控制面组（控制台前端跨域需求）
- 中间件链顺序：RequestMeta -> Recovery -> AccessLog -> [组专属中间件]

### 错误 envelope

统一错误响应格式（来自 PRD §7.5）：
`{ "error": { "code": "...", "message": "...", "type": "...", "param": null, "request_id": "...", "details": {} } }`
骨架阶段提供一个 `httperr` helper 包，供 handler 统一返回错误。

### 优雅关闭（参考 gva `core/server_run.go`）

- 通过 fx.Lifecycle hook 注册启动与停止钩子（不手写信号监听主循环）
- 启动：HTTP server `ListenAndServe` 在 `OnStart`，DB/Redis `Connect`/`Ping` 在各自构造函数或 `OnStart` hook
- 停止：收到 SIGTERM/SIGINT 后 fx.App 触发 `OnStop`，按依赖逆序执行：先 `http.Server.Shutdown` 停止接收新连接并等待在途请求（含 SSE 长连接，留足时间或主动关闭），再关闭 DB/Redis 连接
- fx.App 负责信号监听与整体协调，`cmd/gateway/main.go` 只需 `app.Run()`（或 `app.Start()` + 等待信号 + `app.Stop()`）

### DDD 边界校验

- Domain 层包不 import gin/mongo/redis/viper/zap
- Infrastructure 实现 Domain 定义的接口（骨架阶段 Domain 可暂无接口，但目录与依赖边界就位）
- Application 层不 import interfaces/infrastructure

### 参考来源

- 配置/日志/DB/Redis/路由/中间件/优雅关闭的实现模式参考 gin-vue-admin `server/core/`、`server/initialize/`、`server/middleware/`、`server/config/`，按 DDD 改造为基础设施层实现
- 不照搬 gva 的 `global.GVA_*` 全局单例；改为 fx 依赖注入，组件通过构造函数参数持有依赖，由 `fx.App` 装配与生命周期管理

## Testing Decisions

### 测试 seam：HTTP 端到端启动

启动服务后通过 HTTP 请求验证骨架就位。只测外部行为，不测内部实现。

**好测试的标准**：
- `GET /health` 返回 200 + JSON `{"status":"ok"}`
- `GET /admin/v1/ping` 返回 200 + JSON `{"pong":true}`
- 响应头包含 `X-Request-Id`（RequestMeta 中间件就位）
- 关闭配置中的 Redis 开关时服务仍能启动（`/health` 仍 200）
- 发送一个触发 panic 的测试路由（仅测试用）时返回 500 + 错误 envelope（Recovery 就位）
- 配置中 CORS 白名单模式：跨域请求返回正确的 CORS 头

**被测模块**：`cmd/gateway/main.go`（启动）、`internal/interfaces/http/`（路由/中间件）、`internal/infrastructure/server/`（HTTP server）

**测试 prior art**：项目无既有测试（从零开始）；gin-vue-admin 也无端到端启动测试。骨架阶段用 Go 标准 `net/http/httptest` + 真实启动一个测试 server 即可。

### 其他测试

- `go build ./...` 通过（编译期 DDD 边界检查：Domain 包不 import 框架）
- 可选：用 `go list -deps ./internal/domain/... | grep -E "gin|mongo|redis"` 为空作为边界 lint

## Out of Scope

- 任何业务聚合（Org/App/Key/Upstream/LogicalModel 等）- 见账号权限 spec 和 PRD 功能 spec
- Admin JWT/Casbin 鉴权中间件实现 - 见账号权限 spec
- 数据面 Key 鉴权/配额/限流/代理 - 见 PRD 功能 spec
- Web 控制台前端
- Helm chart（仅 docker-compose 本地开发）
- Prometheus /metrics 端点
- wire 依赖注入框架（V1 选用 fx，不引入 wire）
- 数据库 migration 工具（V1 不用 AutoMigrate，集合由文档自然演进，索引按需显式创建）

## Further Notes

- 本 spec 是后续两个 spec（账号权限、PRD 功能）的前置依赖；骨架就位后另外两个 spec 可并行开发
- gin-vue-admin 探索报告见 [探索 agent](7eae9958-309a-4ad0-95e2-63f4ee4bbbb3)，含可照搬文件清单
- 本 spec 对应 PRD 里程碑 M1 之前的基础准备阶段
- ADR 建议在骨架落地时同步补一条：ADR-0001 DDD 四层架构选型（对齐 `/ddd-go-architecture`）
