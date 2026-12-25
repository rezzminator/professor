---
visible-to:
  include: ["main"]
---

# The main chat runs the macOS journey unasked

Binds the main chat; any other agent runs `infra/fence/journey/run.sh --ci-linux|--ci-mac` only when its brief orders it.

- `--ci-mac`: run it yourself whenever a change needs it, god speed or not; never ask, never hold a merge for permission.
- The `ci-tmp/*` branches `--ci-mac` pushes to the parent's and plugins' origins and deletes on exit are the one standing exception to every rule that a push needs the owner's ask in that turn; the script pushes them, never gitter.
- `--ci-linux`, beside `--ci-mac` too: only on the owner's ask in that turn; the Linux journey runs locally, `bash infra/fence/journey/run.sh`.
- No push skips the leak gate: `scripts/leak-check.sh` scans every leaving plugin commit before any push, then the parent pushes through the leak-gated pre-push hook, the plugins last.
