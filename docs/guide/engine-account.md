# Engine account

Run every engine as a separate, unprivileged OS account, so an agent that goes wrong cannot read your private files or touch anything root-owned.

## Contents

- [The key](#the-key)
- [Why use it](#why-use-it)
- [Fail-closed](#fail-closed)
- [Host setup](#host-setup)
- [What pfm does itself](#what-pfm-does-itself)
- [Known limits](#known-limits)

## The key

`engineAccount` is a top-level, machine-wide key in `pfm.config.json`, default `""`.

- Empty: every engine runs as the user who runs pfm, exactly as before.
- Set to a local account name: pfm starts every engine process (Claude Code, Codex, OpenCode; interactive, headless and app-server) as that account through `sudo -n -u {account}`. pfm itself, tmux, Herdr and the seat-host keep running as the launching user.

The engine keeps the launching user's `HOME`, `CLAUDE_CONFIG_DIR`, `CODEX_HOME` and OpenCode folders, so logins and settings are shared between the two sides.

The examples below use the invented account `pfm-agent` and the invented launching user `alice`.

## Why use it

The engine cannot touch the launching user's private files, or anything root-owned, unless it types `sudo` itself. What the account may do with sudo is the host's sudoers decision.

## Fail-closed

A name that is not a local account, or that resolves to uid 0, refuses every engine start (exit 126) with an error naming `engineAccount`. pfm never falls back to starting the engine as the launching user.

## Host setup

Do these in order.

1. Create the account, non-root:

   ```bash
   sudo useradd --create-home --user-group pfm-agent
   ```

2. Add a sudoers rule that lets the launching user run programs as the account with its environment carried:

   ```text
   alice ALL=(pfm-agent) NOPASSWD:SETENV: ALL
   ```

   `SETENV` is required: pfm passes the engine's environment through `--preserve-env` plus explicit `HOME=` and `PATH=` words, because sudo-rs ignores `-E`. Add a sudo rule for the account itself only if the engine should be able to escalate.

3. Add the launching user to the account's group, then log out and in again:

   ```bash
   sudo usermod -aG pfm-agent alice
   ```

   Until the login carries the group, pfm's shared directories and sockets fail with a named error.

4. Grant the group access with ACLs (needs the `acl` package):
   - Traverse (`x`) on `HOME`'s parents and on `~/.local`, `~/.config`, `~/.local/share` and `~/.local/state`.
   - Read-write with default ACLs on `HOME` itself, non-recursive `rwx`, because Claude rewrites `~/.claude.json` atomically.
   - Read-write, recursive, with default ACLs on the Claude config dir, `~/.codex`, the OpenCode config, share and state dirs, `~/.local/state/pfm`, `~/.cache`, and each project folder the engine edits:

     ```bash
     setfacl -R -m g:pfm-agent:rwX -m d:g:pfm-agent:rwX {dir}
     ```

   - Read-execute on `~/.local/bin` and on the plugin copies under `~/.local/share`.
   - `x` for the account on Herdr's config folder.

5. Set the key in `pfm.config.json`:

   ```json
   { "engineAccount": "pfm-agent" }
   ```

## What pfm does itself

Once the key is set, pfm:

- makes its per-user tmux and temp folders setgid `2770` under the account's group;
- grants the account access to each tmux chat server with `tmux server-access -a`;
- opens Herdr's socket `0660` to the group when it starts a chat;
- keys its statusline and usage caches by the launching user, so both sides share them;
- ends, restarts and probes engine processes owned by the account by relaying signals through `sudo -n -u {account} kill`.

## Known limits

- A Herdr restart on its own recreates its socket `0600` until pfm next starts a chat.
- `pfm doctor` has no row checking the account setup.
- pfm cannot read the account's processes' environment, open files or cwd.
- Version and plugin-management probes (`claude --version`, plugin installs) still run as the launching user.
