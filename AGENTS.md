## 本机开发环境

本机构建、测试或依赖本地中间件前，读 **`~/.agents/development-environment.md`**（或技能 `development-environment`）。

## Agent skills

### Issue tracker

版本化产品需求在 `docs/prd/`。本地执行用的 issues 与 specs 若存在，放在 `.scratch/<feature>/`。`.scratch/` 与 `docs/agents/` 按 `.gitignore` 忽略；新克隆的仓库不包含这些路径，也不要把它们重新纳入版本控制。

- 每个 feature 一个目录：`.scratch/<feature-slug>/`
- 本地 spec（若使用）：`.scratch/<feature-slug>/specs/spec.md`
- Implementation issues 每个 ticket 一个文件：`.scratch/<feature-slug>/issues/<NN>-<slug>.md`，从 `01` 起编号
- Triage state 记在 issue 文件顶部附近的 `Status:` 行
- Comments 追加到文件底部的 `## Comments`

Skill 要求“publish to the issue tracker”时，在 `.scratch/<feature-slug>/` 下创建文件；要求“fetch the relevant ticket”时，读取引用路径处的文件。

### Triage labels

| Label | Meaning |
| --- | --- |
| `needs-triage` | Maintainer needs to evaluate this issue |
| `needs-info` | Waiting on reporter for more information |
| `ready-for-agent` | Fully specified, ready for an AFK agent |
| `ready-for-human` | Requires human implementation |
| `wontfix` | Will not be actioned |

Skill 提到 triage role 时，使用上表中的 label 字符串。

### Domain docs

Single-context：根目录 `CONTEXT.md` 与 `docs/adr/`。产品范围见 `docs/prd/v1-prd.md`。输出中的领域用语跟随 `CONTEXT.md`；若结论与现有 ADR 冲突，明确指出，不要静默覆盖。

### Frontend visual style

Before implementing or reviewing frontend UI, read `docs/design/frontend-visual-style.md` and inspect its reference image. The approved direction is **Midnight / Cobalt（午夜蓝 × 雾白）**: dark navigation, light content surfaces, and cobalt-blue interaction accents. Reuse centralized design tokens; do not introduce a different visual theme without user approval. The reference image is a visual baseline, not a source of API contracts or fixed business requirements. 控制台界面尚未实现。
