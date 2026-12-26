# V1 后端一致性、恢复与迁移契约

日期：2026-12-20
状态：设计基线；Tenant/部门树、管理范围、直属治理、禁用传播与 Redis 会话已确认，见 [ADR-0006](../adr/0006-tenant-hierarchy-and-redis-session.md)。账号/角色/API 授权、菜单导航及在线会话已实现，其余资源与数据面协议仍待实现验证，不是完整运行保证。

配套：[模型与 ER](backend-data-model.md)、[表结构字典](backend-table-dictionary.md)、[ADR-0003](../adr/0003-admin-identity-and-session.md)、[ADR-0004](../adr/0004-resource-lifecycle-and-governance-contracts.md)、[ADR-0005](../adr/0005-authority-and-recovery-boundaries.md)。

## 1. 身份、授权与变更边界

### 1.1 一次管理请求

1. 用成熟 JWT 库校验固定允许的签名算法、签名、issuer 和时间；JWT 只提供身份/会话标识，不信任其中的旧角色、Tenant 或 Org。
2. 在 Redis 校验 sid、有效期、当前/宽限内上一代 jti；在 PostgreSQL 一致快照中读取账号、角色、tenant_id/org_id、凭证版本、session_epoch 和 `auth_version`。检查账号 active、未软删，Redis/JWT 与 PG 版本及归属一致。强制改密账号仅可访问 profile、改密、退出白名单。
3. 获取同一 `auth_version` 的不可变 Casbin 快照。`sub=RoleID`，`g(child,parent)` 只表示同 scope 继承；以角色关系匹配 API 路由模板与 HTTP method，不用仅比较角色相等的 matcher。加载必须使用同一数据库快照，完成后整体替换，不暴露半套策略。加载失败或版本无法确认返回 503，不借旧权限放行。
4. 独立执行数据范围检查：平台仅在其 API 权限内跨 Tenant；非平台必须先约束 tenant_id，账号只归属一个 Org；App 角色还需当前负责人绑定。Tenant scope 在本租户内管理全部 Org；Org scope 只覆盖自身部门及子树，不能访问兄弟部门；App scope 限同部门的显式负责人绑定。显式超出当前 Tenant/部门/App 范围的路径返回 403；通过不透明资源 ID 查询时用范围约束 SQL，查不到统一 404，不能先无范围读取再在响应层过滤。
5. 写用例在事务内重新校验安全状态与目标范围。与撤销/授权变更并发时通过授权锁序列化，避免在校验后凭旧身份提交。已完成校验的在途读请求不承诺回溯撤销。

角色树、角色授权、账号角色变更、负责人绑定与“最后一个可用平台管理员”检查在短授权事务中序列化；禁止删除、禁用、降权最后一个可用平台管理员。检查授权集合包含继承权限，不能只比较 scope 名称或角色名称。Tenant/Org 管理者只能在自身范围委派可委派且不超自身 API 权限的角色；Org 不可授予 tenant/platform scope，委派不能扩大成员的目标部门范围。菜单继承仅影响导航，不授予 API 权限。登录/改密等受控认证流程单独处理，不因缺少菜单/API 目录条目被锁死。

当前账号/角色/菜单实现：每次管理操作在 PG 事务中完整加载并构建只读 Casbin 策略，不使用跨请求缓存或通知；读取使用 REPEATABLE READ 只读快照。写入使用 READ COMMITTED，在任何安全读取前取得共享授权 advisory lock，并锁定 config_revision 防止恢复命令并发推进 epoch。变更、有效权限全集检查、auth_version 递增与安全审计一并提交；失败全部回滚。App 负责人绑定和完整资源治理不在此切片，后续写用例必须遵守同一授权锁序；资源/版本行的组合锁顺序见 §1.4。

事务边界由 Application 的具名管理用例决定，通过 Domain 定义的事务/存储端口执行。Infrastructure 在回调前取得上述锁，负责 SQL 与提交/回滚；Domain Authority 依据事务内事实执行身份、委派、数据范围和最后管理员检查。Handler 仅处理协议转换，仓储不承担业务操作分发或权限决策。

初始化、改密与管理写入共享上述授权锁序；身份用例同样由 Application 在事务内读取当前事实、调用领域检查、保存数据和版本。改密要求原哈希、当前身份、凭证/授权版本和登录代际仍一致，审计失败全部回滚。初始化在锁外计算哈希、锁内复查账号存在性，不覆盖已禁用或软删除账号。角色继承图和部门遍历完整性由领域校验，存储查询始终有界。

菜单写入复用同一授权事务。菜单只影响导航；隐藏节点排除整个子树，未授权祖先 route=null，仅作容器。角色菜单替换和角色/API 修改共用 role.version；删除叶节点会级联删除关联并推进直接关联角色 version。0004 迁移与管理写入共享授权锁，若已有账号但升级后无完整平台管理员则整次迁移失败；不自动扩权自定义角色。种子只首次迁移写入，不随启动或重复迁移覆盖人工修改。

### 1.2 JWT + Redis 会话与续签

- 登录先验证并在线复查账号，再成功写 Redis sid，最后返回 JWT；会话缺失 401，Redis 故障 503，不回退纯 JWT 验签。
- 续签由 Redis 原子比较/更新 jti；并发上一代请求只能复用当前 claims，不能无限续命。当前默认单 token 30 分钟、绝对会话 12 小时、临期 5 分钟续签、上一代宽限最多 30 秒；响应头为 `X-New-Token` 与 `X-New-Expires-At`，宽限和续签均不能突破截止时间。
- 登出删除 sid；改密、禁用/删除在 PG 递增 credential_version，Redis 清理失败也不能继续接受旧 token。PG/Redis 不存在跨存储事务。
- Redis 恢复可能导致已删 sid 复现，须先停管理认证、在 PG 递增 session_epoch 使旧登录失效，再恢复登录入口；不能仅依赖 Redis 自己保存的代际。
- 完整字段、竞争与恢复边界见[设计说明 §4](tenant-and-session-revision.md#4-redis-在线会话)。不建 PG 会话表，不保存完整 JWT。

### 1.3 配置版本与凭证

资源变更、对应 auth/data version 和敏感管理审计同 PostgreSQL 事务提交。通知只在提交后发出，用于加速刷新；丢通知由短 TTL 拉取兜底。通知不是撤权依据。

新请求在线确认 Key/App/直属 Org 的归属、Tenant 状态及完整祖先链启停、有效配置版本；缓存只使用与所读版本一致的完整快照。上游首次调用和实际切备前重新检查安全状态/白名单及租约；旧快照不得继续扩张出站权限。已启动上游调用不强制回溯中止；调用期权重及预算周期固定，不按后来配置回算。PostgreSQL 不可用时不得用 TTL 内旧认证结果继续接流量。

Key 明文由成熟安全随机实现生成，仅响应一次；只存摘要及短展示前缀。默认轮换在锁定旧 Key 的同事务中新建、吊销并发布版本；若使用 PRD 已有的 `revoke_old:false`，旧 Key 仍受原过期/吊销规则约束，不被默认为失效；响应丢失不能取回明文，只能再创建/轮换。上游凭证使用成熟 AEAD 库，外部注入版本化密钥；密文封装及密钥标识随资源保存，不自创加密算法，不记录真实凭证。密钥轮换属于后续安全管理实现，不增加第二个凭证事实源。

### 1.4 部门树、禁用与范围一致性

- 邻接表 parent_id 在同 Tenant 结构写锁下创建并检查完整祖先链，拒绝跨 Tenant、循环、自引用；V1 不开放改父节点/账号调部门接口，不引入 closure table。
- Org scope 以有界递归查询取得自身与后代，必须同时约束 tenant_id；该集合用于列表、详情、写入及报表，不可只在 handler 过滤。树/授权变更写操作与安全校验序列化；TTL 或通知不是范围真相。
- 数据面放行和实际切备前检查 Tenant、从根到直属 Org、App/Key 各自状态；Tenant disabled 阻断整个租户，任一祖先 disabled 阻断其子树。禁用只改当前节点和发布版本，不批量覆盖子状态；恢复不清配额、不复活 Key，也不覆盖后代原有 disabled。
- 启停不是预算继承：父 Org 额度用尽或白名单为空，不影响子 Org 的直属预算/白名单；父 Org disabled 则阻断其子树。上游调用已经启动的不回溯撤销，跨过安全校验边界的在途请求不承诺强制终止。
- 控制面资源 disabled 不等于账号 disabled；仍按账号当前状态及 API/数据范围授权受控恢复，不能因恢复需求绕过 Tenant/Org 隔离。新增部门/账号时需验证目标归属和父范围，不允许用另一个 Tenant 的 id 拼接绑定。
- 涉及结构/授权和数据配置的组合写入锁序：授权写锁（如需）→ Tenant 结构行（如需）→ Org gate（多 Org 按 ID）→ 资源行 → config_revision。纯数据面只持 Org/请求短锁，不在上游 HTTP 时持任何此类锁，也不依赖 Tenant 全局预算锁。

## 2. 执行、Token 与 Usage

- 每次入站生成内部 UUID。调用方 request_id 仅供关联，重复提交会产生独立调用，不构成 HTTP 幂等保证。
- 可信 Key 认证后的 Chat/Embeddings 写入 `meter.requests`；无效认证只尽力写审计，不冒填 Tenant/Org。模型未解析时 logical_model 为空，不把任意输入当统计维度。
- 记录入站 started_at、预算判定 budget_at、有限 deadline 和续租期限，保存权重、输入估算、最大输出估算、最多尝试次数及预留量。没有 max_tokens 时必须使用有界默认输出预算；不允许无界租约或无界输出估算。建议四位小数权重、上限 1000，精确十进制运算并拒绝超精度输入。
- 每次外部调用**之前**在 PostgreSQL 提交 attempt 记录，同时 CAS 检查请求仍可执行且租约有效。不能因为日志写入失败仍发出请求。首次与备用各最多一次；流已向客户端提交内容后不切备，不拼接两段模型响应。
- 完成一个入站请求，将各实际尝试（包括已产生消费的失败尝试）的 raw prompt/completion 相加，再算 `ceil(raw_total × weight_snapshot)`，只取整一次。例如两次尝试各 1 raw token、权重 0.5，合计计费 1，不是分别取整得到 2。不得只算最后成功尝试，也不得按 attempt 分别取整后相加。用整数/十进制并检查溢出。
- 一个 request_pk 只有一行 Usage；写 Usage 与请求终态同事务。已知未调用可以精确记 0/none；未能确认的调用保留 NULL attempt 用量，并生成 provisional/recovery_estimate，不伪装精确 0。
- 上游没返回 usage 时采用估算并标明来源；SSE 断开、客户端取消后尽力结算已消费部分。HTTP 已提交 200 不排除 error_code，错误统计需包含流中错误。
- 恢复更正替换同一 Usage 行并增加 version，不插入第二条消费。按已同步版本对配额做差额，禁止再次完整累加。重复完成回调必须核对已有事实，冲突结果交恢复流程，不覆盖已知精确结果。

## 3. 周期、预留与热状态

### 3.1 预算与时区

每请求最多四项：直属 Org 日/月与 App 日/月。Tenant/祖先部门不参与配额，Org 桶仅统计直属 App，不汇总子树消费。配额单位均为计费 Token。budget_at 由数据库时钟在准备预算时确定；若准备后跨越桶边界仍未 admitted，取消该 prepared 意图后重新准备，不用过期桶接新流量。admitted 后固定桶边界，跨午夜/跨月结算仍回写原桶。

周期按配置 IANA 时区的自然日/月计算，保存 UTC 的 `[start,end)` 与时区快照；不能按固定 24 小时/30 天计算，需覆盖夏令时与月份长度。

时区修改记录旧时区下一个边界为 effective_at；到点在 Org 锁下生效。首个新时区桶：`start=max(新时区自然周期起点,effective_at)`，end 为该点之后的新时区自然边界；此后回归完整自然周期，不重叠追溯旧桶。例如旧 UTC 日桶在 2026-12-20 00:00Z 结束后改为 Asia/Shanghai，首个新桶为 `[2026-12-20 00:00Z,2026-12-20 16:00Z)`，不是回溯到前一日 16:00Z。日/月策略独立切换。再次改待生效时区只替换目标，不推迟已经安排的旧周期边界；旧预留项不改写。

提额/降额保留 used/reserved；降额至已用以下时只拒绝新占用，不冲销历史。禁用策略停止约束新请求，但保留历史；重启用或中途新增需纳入当前桶已有消费和在途占用，不能从零开始。

### 3.2 保守预留和限制

初版在入站按**当前可能且已授权的最多两次尝试**估算总输入和输出，再按请求权重预留；可用备用也计入预算，未授权备用不计入且不得尝试。此方案可能拒绝实际仅主调用就能完成的请求，是实现的保守代价，不修改主允备拒的授权规则。所有已认证调用均持久化执行/估算事实，即使当时无配额，便于后续新增策略恢复在途占用。

实际费用超预留仍如实入账，可能使 used 超 limit；耗尽后拒绝新请求。估算不是上游消费的可靠硬上限，本方案不承诺零超支，也不保证在未知调用恢复时得到精确费用。

### 3.3 一致性单位

- `quota.runtime_orgs` 的行锁串行化同 Org 的短治理事务。事务中只做有超时的 Redis 操作和数据库操作，**不跨上游 HTTP/流式生命周期持锁**。
- Redis 每 Tenant/直属 Org 一个 Hash，包括 generation、revision、预期桶清单、各桶 used/reserved 和配置版本。所有预算先完整校验再一次判断、变更；不得 Org 成功后 App 失败还留下半份预留。
- PostgreSQL runtime 的 generation/revision 必须和 Redis 一致。Hash/预期字段缺失、数值非法、版本不符一律不可用，不补 0。按 `{tenant_uuid:org_uuid}` hash tag 保证同槽，Hash 内也核对 Tenant/Org 身份。
- Redis 脚本先校验字段、代际、数值范围和全部预算，再以一次多字段 HSET 同时写入所有新计数和 revision，不在前后分散修改；脚本报错不等于自动回滚，任何写入结果不明均进入恢复。对 Lua 数值路径约束安全整数范围及累加溢出；超过支持范围停止治理并报警，不静默截断。
- 不声称 PostgreSQL+Redis 原子提交。结果不明靠版本差异、持久意图与重建解决，不靠盲重试 INCR。Redis 故障转移或连接重建后也要重新确认代际与版本。

## 4. 预留、结算和恢复协议

以下所有配额策略变更、attempt 状态推进、终态写入和恢复都遵守相同 Org 锁/状态 CAS 边界。组合管理事务遵守 §1.4 的统一锁序（涉及组织结构时先 Tenant 再 Org），不能逆序获取授权/结构锁。纯数据面只持 Org/请求锁，不取授权全局写锁，避免锁序倒置。

### 4.1 放行

1. 在短事务中锁 Org gate，确认策略和当前周期，写 requests、prepared reservation 与最多四个 items；提交。prepared 不是放行凭证，不能发上游。
2. 再次锁 Org gate，检查请求仍为 prepared、未过期，清理/同步已有未完成结算。如果 gate 非 ready，或发现任何热状态歧义，则先恢复，不继续此次放行。
3. Redis 原子比较 generation/revision 并判定所有预算。额度确实不足时持久化 rejected 与零 Usage，返回 429 quota_exceeded（确定的 scope/period，建议固定 Org日、Org月、App日、App月顺序）。依赖或状态故障返回 503 governance_unavailable，不当作 429。
4. 足够时 Redis 增加各项 reserved 并将 revision 加一；同一个仍持锁的 PostgreSQL 事务写 admitted_at、phase=reserved 和对应 revision，提交成功后才允许调用。
5. Redis 成功而 PostgreSQL 回滚/提交结果不明时，不发送上游，不原地盲加第二次。重读 durable 状态并核对版本；不明则 gate 停止放行，重建。

无预算项时仍保存请求执行日志。启用 QPS 时 Redis 故障也不绕过该治理；完全未启用任何 Redis 治理的路径不必人为制造 Redis 依赖，但认证和调用日志仍依赖 PostgreSQL。

### 4.2 结算

1. 短事务锁 Org gate 和请求，通过 CAS 将 Usage、请求终态、reservation finalized_usage_version/phase 一起持久化；先获得事实，再改热计数。正常精确结果不得被恢复估算覆盖。
2. 下一短事务在同 Org 锁下，核对已同步版本和热代际；将该请求预留转为实际 used（或应用更正差额），Redis revision 加一，再提交 PG revision 和 redis_synced_usage_version。重复相同 Usage 版本不重复扣减。
3. 两事务间存在“durable 已完成、Redis 未同步”的窗口；新预留必须检查并先完成待同步，或直接从日志重建。不能只比 revision 就跳过待同步账目。Redis 返回不明或 PG 提交不明同样触发恢复。
4. Redis 失败时保留旧占用并使 gate 不可用，不先退款。在途可以持久完成；无须等 Redis 恢复才把已知结果记入 PostgreSQL。PG 失败时保留原预留；尚未开始的调用不能开始，已开始请求尽力记录并报警，依靠过期租约恢复。已向客户端发出的字节不能撤回，不承诺故障时仍得到精确上游用量。

### 4.3 恢复与取消

- 先在 Org 锁下置 rebuilding、更新 generation，停止该 Org 新放行。恢复用一致快照读取持久请求、预留与 Usage。小数据量可短锁内重建；超出事务预算时保持 rebuilding 分批读取，再在锁下核对版本/增量，不能长时间持锁扫全库。
- prepared 从未 admitted 且没有 attempt：以 CAS 撤销并在同事务写零 Usage/请求终态，可释放；暂停的原执行者必须再次检查 CAS，不能从内存 prepared 状态发送。reserved 但无 attempt 的请求仅在请求已被恢复者终止后才可精确取消。
- 已有 attempt 但进程失联：可能已发出、也可能未发出，不能自动退款。有限租约到期后 fenced 为 recovered_unknown；按已知消费加未知尝试的保守估算形成 provisional Usage。禁止恢复后再启动新的备用/重试；已标记 started 的外部调用无法由数据库锁真正撤回，应保守计量并容许后续有证据的更正。
- 过期并非释放条件。租约续期必须验证执行权；取消与 attempt 创建在同一锁/CAS 规则下互斥。不得删掉预留后允许迟到 worker 继续新增 attempt。
- 重建 used：按 budget_at、policy 范围与桶边界聚合 durable Usage；历史已有 items 时以其边界为准，避免时区重划。重建 reserved：纳入尚未终态的已 admitted 请求估算，不再对已有 Usage 的请求重复占用。Usage 修正与恢复均不增加 request_count。
- 新增/重启策略在同 Org 维护屏障下，按当前桶回填既有 Usage 及在途请求 items；在途请求未来结算必须看到新增 items。每请求最多四个稳定 policy ID，不另建重复策略。旧版本二进制不遵守此协议时，先停接流量并排空，再启用治理；不能无缝混跑后声称准确。
- 完整生成新 Hash、清单和 revision，PG 确认 ready 后才重新放行；部分写入/结果不明仍保持不可用。重建期间终态可先持久化，但最终发布要核对这些增量。旧桶有未结算引用时不能 TTL 删除。
- 恢复任务依靠行锁和状态版本多实例互斥；暴露不可用 Org、未同步数、最老预留年龄、provisional 数和重建耗时。人工处理不能直接把计数清零。

### 4.4 故障判定表

| 情况 | 新请求 | 在途/恢复 |
|---|---|---|
| 配额确实用尽 | 429 quota_exceeded | 已放行调用如实结算，可超额 |
| Redis 超时、Hash 缺失、预期桶丢失 | 受影响治理请求 503 | 保留占用，durable 结算后重建 |
| PG 不可用 | 管理和已认证代理路径 503 | 尽力收敛，不再开始新 attempt；无法证明的消费待恢复 |
| Redis 成功、PG 回滚/响应丢失 | 不盲重试，不放行不明请求 | generation/revision 核对后重建 |
| Usage 已落库、Redis 未更新 | 先同步/重建，否则 503 | 单行 Usage + 同步版本避免重复扣费 |
| 进程死在发上游前/后 | 该请求不得盲重发 | 无 attempt 且 fenced 才可零；有 attempt 按未知消费处理 |
| 客户端取消/SSE 断流 | 不因此重试上游 | 已消费仍收费；usage 缺失估算并标记 |
| 请求审计写失败 | 不单独阻断数据面 | 丢失指标/告警；不能丢计量事实后称作审计降级 |
| 管理事件写失败 | 敏感配置变更回滚 | 不提交一半变更或无留痕成功 |

## 5. 查询与保留

- Usage 默认通过 requests + 单行 usage_records 聚合；raw、billable、estimated/provisional 口径分开。请求数为有 Usage 的请求数，进行中单独展示不计作已结算；已认证拒绝可计一条零用量失败，未认证失败仅属于审计。
- Usage 统计时间用 started_at；配额桶用 budget_at，排队跨边界时二者可能不同，接口说明这一区别。维度仅使用已验证 logical_model。fallback 细节读 attempts，request_logs 的末次上游不是完整调用链。
- 所有查询先从在线身份约束 tenant_id，再施加 tenant/org/app scope：Tenant 管理员本租户全部，Org 管理员本部门子树，App 负责人本部门绑定 App。分页/聚合/详情/写入遵守同一范围；客户端 tenant_id/org_id 只可缩小范围，不能覆盖授权范围。平台跨 Tenant 查询仍有时间与资源上限。Usage 的“子树报表”只是查询汇总，不改变直属 Org 预算口径；祖先部门关系不写回历史请求。
- 工程默认建议：`[start,end)`，一次最多 31 天、page_size 默认 50/最多 200、稳定 `(时间,id)` 游标、数据库查询超时 5 秒；超范围返回参数错误，超时返回服务错误，不自动无界扫描。具体 API 参数需对应业务 ticket 落定，不能据此声称接口已发布。
- quota status 建议以 `period=day|month` 选择单对象响应；并存时缺 period 返回 400，仅一项时可省略。响应包括 raw/billable 单位说明、reserved 与 reset_at，不把“状态不可用”伪装为 remaining=limit。
- Usage、请求审计、管理事件默认至少 90 天，可延长。初版不提供独立永久聚合报表，查询窗口外返回实际覆盖范围，不能声称永久完整。
- 清理按有界批次/事务执行，先子后父；跳过进行中、provisional 未解决、未同步结算、待恢复及仍被活跃桶引用的请求与其依赖。已经结束但所属当前预算桶仍需要的事实也不可清理。保留延长需容量告警，未知消费不能仅因超过 90 天抹掉。
- 请求审计可与计量分开清理，但不能据此级联删除 meter/quota。凭证正文、密码哈希、明文 Key 和上游密文不进入查询快照或日志。

## 6. 迁移、初始化与任务切片

1. 使用独立显式 migration 命令，不在普通服务启动无条件执行 DDL。部署先迁移再启动新版本；schema 版本不兼容时拒绝启动。当前仓库没有单独的 readiness 探针。
2. 迁移版本单调新增并记录文件校验和；已执行脚本不改写，校验不符拒绝执行。runner 必须在**同一固定 PostgreSQL 连接**获取和释放迁移 advisory lock，不通过连接池的两次任意 Exec 假装锁住同一会话。
3. 设置上下文、lock_timeout、statement_timeout 和锁释放 finally/defer。普通 DDL 与成功记录同事务，失败回滚且不记成功。非事务 DDL 单独显式恢复流程；初批不依赖此类操作。失败停止部署，不自动执行可能丢数据的 down。
4. 升级采用 expand → 兼容读取/回填 → 切换 → 后续收缩；有界、可重试回填与版本控制。不在新版本首次上线就删旧列；备份和还原演练由交付 ticket 验证。
5. 账号切片已建 role/user、config_revision（含 session_epoch）和统一 Tenant/Org 最小身份表；会话仅存 Redis，不建 PG session 表。随后已补管理事件、API 权限、菜单及角色菜单关联。App、代理/计量/配额仍随各切片增量创建。父子层级/四类 scope 已纳入最小身份约束。
6. bootstrap 用稳定 role code/用户名唯一约束与事务锁串行化：空库先要求显式初始密码；密码 hash 生成不入日志，事务内复查存在性后创建。两个实例同时初始化只创建一份角色/账号，不覆盖已存在账号的密码、角色或强制改密状态。
7. 已有种子账号时重启不要求再次提供初始密码，也不执行“密码同步”；已有账号被禁用/删除不能自动复活。首次尚未完成且缺密码时初始化失败并不开放可用管理登录；恢复管理员须专用受控运维流程。
8. 当前 runner 使用 pgx 与内嵌 SQL，不引入新的迁移框架。已执行的业务 SQL 见 `internal/infrastructure/persistence/postgres/migrations/`。尚未使用的表仍在首次使用的垂直切片中补 migration、约束测试、真实数据库验证与操作文档；更改本设计业务边界须回到 ADR/用户确认。

## 7. 场景走查

以下场景覆盖当前模型。账号、会话、角色授权和菜单中已由 `internal/integration` 覆盖的场景，以[开发文档](../development.md)的真实 PostgreSQL + Redis 验收说明为准。数据面、App 负责人、Key、上游、配额与请求审计场景仍是设计推演，不代表运行验收。

| 场景 | 预期结果与依据 | 后续验收所属 |
|---|---|---|
| 跨 Tenant / 兄弟部门访问与负责人绑定 | Tenant 范围先过滤；Org 仅子树；App 负责人不跨部门；越界路径 403、范围查询 404，复合 FK 阻止错绑 | account-rbac/03、data-plane-proxy/01 |
| 两请求同时创建相同 slug | Org 全局/App Org内 UQ；一方成功，冲突映射 409 | data-plane-proxy/01 |
| 两实例同时初始化、重启且密码已改 | bootstrap 锁+唯一约束；仅创建一次，不重置密码 | account-rbac/01 |
| 两实例同时续签、改密与旧 token 并发 | Redis jti CAS 仅换一代；在线凭证版本/会话撤销阻止后续旧 token | account-rbac/02 |
| 降权/禁用最后一个平台管理员 | 授权事务序列化，拒绝破坏最后可用管理员 | account-rbac/03 |
| Key 并发轮换或成功响应丢失 | 旧 Key 行锁；仅一方轮换，旧 Key 失效；明文不可取回 | data-plane-proxy/02 |
| 删除仍被模型/白名单引用的上游 | FK RESTRICT；409；无引用才硬删，历史快照保留 | data-plane-proxy/03–04 |
| 主允备拒、主失败、双尝试计量 | 主成功可用；备用无权不得调用；实际双调用各自留 attempt、合计后取整 | data-plane-proxy/07、09、11 |
| SSE 发出 200 后断开或上游中断 | 不切备；保留 error_code；结算已消费，未知部分标记估算 | data-plane-proxy/06、11–12 |
| 并发请求争用 Org/App 日/月四预算 | Org 短锁+一次 Redis 全判定；不足不得残留半份占用 | data-plane-proxy/12 |
| 重复完成、恢复任务与正常完成竞争 | 请求 CAS/Usage PK/同步版本，仅一行事实，不重复计费 | data-plane-proxy/11–12 |
| 跨月在途结算、DST 与改时区 | 固定 budget_at/items；自然周期；首桶截断且无重叠 | data-plane-proxy/12 |
| 新增/重启配额、提额降额 | 同 Org 屏障回填历史和在途；不清零；超额只阻止新增 | data-plane-proxy/12 |
| Redis 成功后 PG 崩溃、故障转移丢 Hash | 新请求 503；版本不一致重建，禁止缺失当零 | data-plane-proxy/12、18 |
| PG 在调用后故障、worker 租约过期后恢复 | 保留占用与不明消费；fencing 禁新增尝试；provisional 可更正 | data-plane-proxy/11–12、18 |
| 历史 Org/App/模型禁用或上游改名删除 | 历史身份/名称/权重快照仍可查询；新调用在线检查拒绝 | data-plane-proxy/01、04、14 |
| 清理超过 90 天但尚未恢复的调用 | 豁免整个恢复依赖集合，不丢桶或消费事实 | data-plane-proxy/14–15、17 |
| migration 并发/校验不符/中途失败 | 固定连接锁；拒改历史；事务回滚；部署停止 | account-rbac/01、data-plane-proxy/17 |
| 非平台单部门与四类 scope | Tenant 管理员即使归属 A 可管理本客户全部；Org 管理员仅 A 子树；App 负责人仅本部门绑定 App | account-rbac/03、data-plane-proxy/01 |
| 部门跨 Tenant 父节点、自引用、祖先循环 | 复合 FK、自引用 CHECK、同 Tenant 结构锁下祖先检查；不开放重组接口 | data-plane-proxy/01 |
| 同部门名称/slug 冲突、另一 Tenant 重名 | Tenant/Org name、slug 全局 UQ；用户名同样全局唯一 | account-rbac/01、data-plane-proxy/01 |
| 父部门白名单空/额度耗尽，但子部门单独配置可用 | 只算直属 Org/App，不继承祖先治理，子部门不因此被拒绝 | data-plane-proxy/09、12 |
| Tenant/父部门禁用后调用子部门 App，再恢复父节点 | 禁用阻断子树；恢复不覆盖子状态、不清配额、不复活 Key | data-plane-proxy/01、05、09 |
| Redis 会话缺失、Redis 故障、恢复旧 sid | 缺失 401、依赖故障 503；恢复门禁先在 PG 推进 epoch，旧 JWT/会话不可复活 | account-rbac/01–02、data-plane-proxy/17–18 |
| Redis 登出与续签并发 | 原子 jti 更新不得重建已删除 sid；退出成功后不因迟到续签复活；旧响应 token 不能重新有效 | account-rbac/02 |
| 改密已提交而 Redis 清理失败 | PG credential_version 已变化，旧 JWT 仍被拒绝；不把跨存储清理失败当账号改密回滚 | account-rbac/02 |

## 8. 实现前尚需验证的工程风险

- 上述走查只证明文档给出了处理路径，不等于数据库约束、Redis 脚本或恢复实现正确。
- 必须实测每请求 PG journal、按 Org 串行短锁、Redis 超时和重建对尾延迟/吞吐的影响；热门 Org 可能成为瓶颈。未测量前不承诺容量数字。
- 故障注入必须覆盖跨存储每个提交间隙、Redis 非回滚脚本错误、迟到 worker、恢复修正和时区过渡。若无法按本协议实现，应先修订设计，不能暗中 fail-open。
- 工程默认参数在对应切片配置和接口测试中固化；它们不是新增未获确认的产品能力。控制面身份/授权相关表和迁移已落地；数据面与治理协议不代表已建表或已通过运行验收。
