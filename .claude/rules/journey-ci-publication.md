---
visible-to:
  include: ["main"]
---

- `infra/fence/journey/run.sh --ci-linux|--ci-mac` pushes and deletes its own `ci-tmp/*` branches on the parent's and plugins' origins: `scripts/leak-check.sh` scans every leaving plugin commit before any push, then the parent pushes through the leak-gated pre-push hook, the plugins last; it is publication, run by the owner or by an agent only on the owner's ask in that turn, never through gitter.
