---
visible-to:
  include: ["main"]
---

# The main chat runs the macOS journey unasked

Binds the main chat; other agents run `infra/fence/journey/run.sh --ci-*` only when briefed to.

- `--ci-mac`: run it whenever a change needs it, god speed or not; never ask or hold a merge for it.
- Its `ci-tmp/*` pushes to parent and plugin origins are the one exception to ask-before-push; the script pushes and deletes them, never gitter.
- `--ci-linux`, even beside `--ci-mac`: only on the owner's ask in that turn; Linux runs locally, `bash infra/fence/journey/run.sh`.
- No push skips the leak gate: `scripts/leak-check.sh` scans leaving plugin commits first, the parent pushes through the pre-push hook, plugins last.
