---
visible-to:
  include: ["main"]
---

# The main chat runs the macOS journey unasked

Binds Claude's main chat (Codex and OpenCode hand the user the command); other agents run `infra/fence/journey/run.sh --ci-*` only when briefed to.

- `--ci-mac`: run it whenever a change needs it, god speed or not; never ask or hold a merge for it.
- The script itself pushes and deletes its `ci-tmp/*` branches on parent and plugin origins, never gitter.
- `--ci-linux`, even beside `--ci-mac`: only on the owner's ask in that turn; Linux runs locally, `bash infra/fence/journey/run.sh`.
- No push skips the leak gate: `scripts/leak-check.sh` scans leaving plugin commits first, the parent pushes through the pre-push hook, plugins last.
