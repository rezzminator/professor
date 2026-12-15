# install-ping

A Cloudflare Worker and D1 database that count real installs of Professor's `pfm` and of every plugin `.claude-plugin/marketplace.json` lists: unique installs, daily-active installs, versions, OS and, for `pfm`, the enabled Professor plugins. `pfm` sends its ping from `pfm/internal/installping/`; each plugin sends its own from its own repo, at session start, as its README's `## Install count` says.

- `POST /v1/ping` takes a JSON body of at most 4096 bytes: `id` (a random UUIDv4 made once per install), `product` (`pfm` or a plugin name the marketplace lists, read at deploy: a plugin added there is accepted after the next deploy; an old name `templates/global/retired.json` files under a successor, as product or in `plugins`, is stored as that successor), `version`, `os`, `arch`, `plugins` (enabled plugins from Professor's own marketplace for `pfm`, `[]` for every other product) and `event` (`install` or `daily`). It answers `204` stored, `400` with a one-line reason, `404` for another path, `405` for another method.
- `GET /` says what the endpoint stores.
- Code: `src/ping.mjs` validates the body and builds the row, `src/index.mjs` is the fetch handler; plain ES modules, no npm dependency.

## Storage

One row per (UTC day, id, product) in the `pings` table (`migrations/`): `day`, `id`, `product`, `version`, `os`, `arch`, `plugins` (a sorted JSON array), `event` and `country`, the two-letter code Cloudflare gives the request (`XX` when it cannot tell, `T1` for Tor; NULL, shown as `?` by `stats.sh`, on rows stored before `migrations/0002_country.sql` was applied). A second ping from the same install that day updates `version`, `os`, `arch`, `plugins` and `country` and keeps `install` if either ping was one.

## Privacy

Stored: the row above and nothing else. Never stored: the IP address, any request header, user agent, a time finer than the day, or anything derived from the machine or the user; the id is random and made on the install. `pfm` sends nothing when the machine `pfm.config.json` sets `"installPing": false` (a project's own file cannot set it) or is unreadable. A client sends nothing when `{PRODUCT}_INSTALL_PING_OFFLINE=1`, the product in upper snake case (`PFM_INSTALL_PING_OFFLINE`, `HARVESTER_INSTALL_PING_OFFLINE`) or `DO_NOT_TRACK` is set (any value but `0` or `false`), under CI, or inside the project's test jail and fence.

## Deploy

From this directory, with Cloudflare credentials wrangler can use:

```bash
CLOUDFLARE_ACCOUNT_ID=… npx --yes wrangler@4 d1 migrations apply install-ping --remote
CLOUDFLARE_ACCOUNT_ID=… npx --yes wrangler@4 deploy
```

## Stats

`./stats.sh` (needs `jq`; `/install-stats` runs it from a chat) runs each read-only query in `stats.sql` against the live database and prints it as an aligned table: unique ids per product, release vs development (`-alpha`, `-dev`) builds, daily active ids over 30 days, ids active in the last 7 and 30 days, ids by OS, ids by country, `pfm` ids per enabled plugin, installs per day, and every install id with its first and last day, version, OS and country. A new query is a new paragraph in `stats.sql`.

## Tests

`node --test infra/install-ping/src/*.test.mjs` (validation, the handler with a fake D1, the upsert and every stats query run against the migration in `node:sqlite`) and `bash infra/install-ping/stats_test.sh`; the gate step `templates.install-ping-tests` runs both.
