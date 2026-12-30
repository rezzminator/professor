# omp accounts

Several omp logins on one machine, each chosen by number like a Claude account, over one set of chats and settings.

## Contents

- [The shape](#the-shape)
- [What an account shares](#what-an-account-shares)
- [Why a home per login](#why-a-home-per-login)
- [What it rests on in omp](#what-it-rests-on-in-omp)
- [Surfaces that stay in sync](#surfaces-that-stay-in-sync)

## The shape

- Account 1 is omp's own agent directory, `~/.omp/agent`. It exists once omp was used, or once `omp.homes` names another account.
- `omp.homes` in the machine config is a list of `{"id": N, "home": DIR}`, `N` from 2. `home` defaults to `~/.omp/profiles/N/agent`, omp's own profile N, so `omp --profile N` typed by hand is the same login. Code: `pfm/internal/config/omp.go` (`ompAccountsWith`).
- A launch sets `PI_CODING_AGENT_DIR` to the account's home and drops `OMP_PROFILE` and `PI_PROFILE`, since a named profile ignores that variable (`pfm/internal/action/headless_omp.go`).
- With two accounts or more the picker's new-chat and resume steps ask for one, and a chat's row shows the account its last launch ran on. A chat pfm never launched shows none.
- The login is made in a chat on that account, with omp's `/login`. pfm neither reads nor copies it.

## What an account shares

`wireOMPAccounts` (`pfm/internal/installer/omp_accounts.go`) makes each home and links into it from account 1:

| Entries | When |
| --- | --- |
| `sessions`, `archive`, `blobs`, `terminal-sessions`, `custom-session-files`, `extensions`, `commands`, `themes`, `config.yml` | always |
| the user's own additions: prompt files, `keybindings.*`, `models.yml`, `mcp.json`, `ssh.json`, `agents`, `skills`, `rules` and more (`ompOptionalEntries`) | once account 1 has them, at the next install |

- An account keeps its own `agent.db`, which holds the login, omp's named secrets and usage, and its own caches, `.env` and prompt history (`history.db`).
- An entry with content of its own, or a link elsewhere, is kept and named; an empty directory gives way to the link. `pfm doctor` prints `omp store=apart` for an account that does not share.
- `pfm uninstall` leaves the homes and their links: the chats stay reachable from each login.
- A chat's files are listed once however many accounts link to them (`transcript.OMPSessions`).

## Why a home per login

omp can also hold several logins in one home. It then ranks them by the quota left, moves a chat to another when one runs out, and `/session pin` ties one chat to one account. That is less to set up, but the account is chosen by omp, after the chat has started, and a pin still gives way to a failover: requests for a strict per-chat account were closed unmerged ([#11401](https://github.com/can1357/oh-my-pi/pull/11401), [#15240](https://github.com/can1357/oh-my-pi/pull/15240)). pfm's accounts are chosen before a chat starts and never change by themselves, so each is a home. Both work together: a second `/login` inside one home still pools there.

A bare omp profile would keep its chats to itself: omp looks a chat up in the active profile only ([#16667](https://github.com/can1357/oh-my-pi/issues/16667), closed as intended). Hence the links, the pattern pfm uses for Claude ([claude-config-dir.md](claude-config-dir.md)) and Pi's profile managers use for Pi.

## What it rests on in omp

Checked against omp 19.9.0:

- omp follows a linked `config.yml` when it writes, keeping the link and the comments.
- A chat's lease is held in one daemon for the machine and keyed by the chat's id, whatever the profile, so two accounts cannot write one chat (`daemon/modules/session-leases.ts`).
- An account with no login yet opens on whatever provider omp finds credentials for in the environment, an AWS profile's Bedrock included, and `/login` moves only a chat that had no model (`refreshAfterLogin`). The person switches with `/model` or a new chat.
- `omp gc` reads the chats through the link. It drops blobs that no chat it sees names, so `sessions`, `archive` and `blobs` are shared together or not at all.

## Surfaces that stay in sync

- `ompSharedEntries` and `ompOptionalEntries` ↔ the table above ↔ omp's agent directory (`packages/utils/src/dirs.ts`): a new kind of chat data omp adds there belongs in the first list.
- `omp.homes` ↔ [INSTALL.md](../../../INSTALL.md#more-than-one-omp-account) ↔ the homes in crosschat's settings (`crosschatsettings.PartOf`).
