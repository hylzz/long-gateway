## Agent skills

### Issue tracker

Issues and PRDs live as local markdown under `.scratch/<feature>/`. See `docs/agents/issue-tracker.md`.

### Triage labels

Default vocabulary: needs-triage, needs-info, ready-for-agent, ready-for-human, wontfix. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: root `CONTEXT.md` + `docs/adr/`. See `docs/agents/domain.md`.

### Frontend visual style

Before implementing or reviewing frontend UI, read `docs/design/frontend-visual-style.md` and inspect its reference image. The approved direction is **Midnight / Cobalt（午夜蓝 × 雾白）**: dark navigation, light content surfaces, and cobalt-blue interaction accents. Reuse centralized design tokens; do not introduce a different visual theme without user approval. The reference image is a visual baseline, not a source of API contracts or fixed business requirements.
