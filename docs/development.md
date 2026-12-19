# 后端本地开发与骨架验收

## 启动

使用 `go.mod` 声明的 Go 版本或更新版本。当前骨架只提供健康检查和控制面连通性检查，不包含登录、模型代理或业务表。

不依赖数据库的最小启动方式：

```bash
go run ./cmd/gateway -c configs/config.example.yaml
curl http://127.0.0.1:8888/health
curl http://127.0.0.1:8888/v1/health
curl http://127.0.0.1:8888/admin/v1/ping
```

使用本机共享 PostgreSQL / Redis：

```bash
# 先启动本机共享基础设施；仓库不维护它们的 Compose 配置。
make db-init
make run
```

`make db-init` 会创建本项目的角色和数据库，不创建业务表；仅用于本地开发，不应对生产数据库运行。生产业务表使用后续显式 SQL migration。

## 配置约定

- 文件选择优先级：`-c` > `LGW_CONFIG` > `configs/config.yaml`。
- 配置值优先级：`LGW_*` 环境变量 > YAML。配置键中的点和连字符替换为下划线，例如 `postgres.password` → `LGW_POSTGRES_PASSWORD`、`system.use-redis` → `LGW_SYSTEM_USE_REDIS`。
- 空环境变量会覆盖 YAML 值。白名单等复杂对象集合放在 YAML 中维护。
- `.env.example` 是变量模板，程序不自动读取 `.env`；可复制后由 shell 或部署平台导入。
- `system.addr` 必须包含端口，HTTP 超时不得为负数，CORS 模式必须是已支持的值。
- 示例密码和 JWT 密钥仅供本地使用；后续启用鉴权前必须替换。

## 热重载范围

**目前只热重载 `cors` 策略。** 每个请求读取一个只读快照；文件保存后，后续控制面请求使用新策略，进行中的请求不切换策略。

- 支持直接写文件和编辑器重命名替换文件。
- YAML 解析或配置校验失败时保留上一版策略，记录不含配置原文的错误提示；修复后继续重载。
- 环境变量仍优先，因此被环境变量覆盖的 CORS 字段不会随 YAML 改变。
- 监听器由 Fx 生命周期管理，停止时关闭并等待回调退出。
- 地址、HTTP 超时、日志、数据库、Redis、JWT 等配置需要重启，不会原地修改启动配置，也不自动重建连接池。

`allow-all` 会反射 Origin 并允许携带凭证，仅适合开发；生产控制面应使用明确白名单。

## 启停与错误契约

- Fx 显式初始化启用的 PostgreSQL 和 Redis，在 HTTP 开始监听前执行有界 Ping；依赖不可用会导致启动失败，关闭开关则不连接。
- HTTP 端口绑定失败会直接导致启动失败，不再由后台协程直接退出进程。
- 正常停止时先关闭 HTTP，再释放 Redis / PostgreSQL；HTTP 等待在途请求的时间不超过停止上下文和 10 秒中的较小值，超时后主动断开连接。
- 未匹配路由返回 `404 not_found`，方法不支持返回 `405 method_not_allowed`，严格 CORS 拒绝返回 `403 cors_origin_denied`。这些响应及 panic 返回统一的 `{ "error": ... }` 格式，`request_id` 与 `X-Request-Id` 一致，空 `details` 输出 `{}`。

## 验收命令

```bash
make test
go test -race ./...
go build ./...
make vet
git diff --check
```

自动测试覆盖文件选择、环境变量覆盖、错误配置拒绝、真实文件事件、CORS 策略切换与失败保留、监听器关闭、Fx 依赖启动验证、端口占用、HTTP 退出和错误响应。默认测试不要求连接本机共享数据库，真实基础设施连通性需要单独做启停验证。
