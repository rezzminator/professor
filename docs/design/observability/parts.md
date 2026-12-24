# Parts and the signals each must give

The catalogue `/design:observability` step 1 maps a project against. A part can be of several kinds and owes the signals of each.

## Finding the parts

List each kind from what the project runs, never from its docs: route and command registries, job and queue definitions, hook and plugin manifests, screens, schedules (cron, timers, workflow files), service and container definitions, the lockfile and settings schema for outside services, migrations for stores, deploy scripts, DNS and certificate configuration. Record the command behind each list. An empty list is `could not look` until its command provably ran; a kind the project does not have is written `none: <the command that finds nothing>`.

## Finding both sides

A connection joins a part to an asker (`in`: it requests the project) or a source (`out`: the project requests it: a store, a service, a file, another program). For a subsystem, the rest of the project is outside too. Askers and sources are parts of the map, found twice, in code and in real traffic, each list with its command as above:

- Askers: access logs and user agents; issued keys, tokens and client ids; webhook and callback registrations; schedulers; proxy and tunnel configuration; the owner's other projects, searched for this one's address, package, command and tool names. The people behind a client are one asker, the client.
- Sources: every outbound call site, connection string, client library, file and socket opened, child process, and DNS name in the configuration, against the connections real traffic shows.
- What only traffic or only code shows is itself a finding: an asker nobody registered, a source nothing reaches.
- An asker that cannot be named is counted as `unknown`, never dropped.
- One whose name may not stand in this repository (a customer, a private project) is a stand-in on the map, `customer 3`; the name stays in the private directory of `build.md` § The document.

## What each kind owes

`Speaks up when` holds the conditions that reach a person unasked, each a required signal of its own, met by a row of the alarm registry (`alarms.md`, which also sets thresholds) and `seen` once both halves of that row's drill passed; the rest is recorded for whoever asks. Required are all signals of a part's kinds but its `not needed` ones.

| Kind | Records | Speaks up when |
| --- | --- | --- |
| Program: anything that starts and stops | start with version and settings by name (no secret), stop with its reason, crash with its stack, a refusal to start, memory and restarts | it crashed, refuses to start, restarts again and again |
| Asker: whoever requests the project | per asker: requests, outcome, duration, its version, last seen; the share of requests with no named asker | a regular asker goes silent; an unknown one appears; one asker's failures or volume leave their range |
| Connection, in or out | sent, received, answered, failed, duration, size, age of what came back, the one id carried or `missing`; where both ends can be read, their two counts and the difference as `lost` | `lost` leaves its range; what comes back is older than its use allows |
| Entry: route, command, tool, hook, screen action | outcome, cause code, duration, id, asker, version | the failed share or the slow share leaves its usual range; an entry in daily use goes silent |
| Background job | the same, plus attempt number and what it waited for | it failed for good; it runs far longer than ever before |
| Schedule | last run, its outcome, the time the next one is due | the next run is overdue |
| Queue | depth, age of the oldest item, retries, dead items, and the id on every item | the oldest item is late; an item died |
| Outside service | per attempt: outcome, status or error class, duration, retry, quota left | it fails beyond its retries; quota or credit nears its end; a key or token nears expiry |
| Paid call, model call | units used (tokens in, out, cached; minutes; items), price, the version that priced it, model or plan answered, prompt version, repair or fallback taken; an unknown price stays unknown | spend per day leaves its range or nears its cap |
| Something read that others shape: a page, a file format, another program's output or screen | version or shape seen, items recognised and not recognised | an unrecognised shape appears; recognised items fall |
| Data feed: crawl, import, sync, export | per source and run: rows read, new, changed, rejected with why, share of empty fields, age of the newest row | zero or far fewer rows than usual, though the run succeeded; the newest row is old |
| Store: database, file store, cache | errors, lock waits, slow queries by name, size and growth, migrations with their outcome | writes fail; growth reaches the limit before someone can act |
| Backup | last good copy, its size, the last restore that was tried | the copy is late, missing, unreadable or shrank; no restore was ever tried |
| Host, container, disk | free space, memory, load, health, restarts, clock | space ends before someone can act; it is unhealthy |
| Public address | reached from outside, status, duration, certificate and domain expiry | unreachable twice in a row; an expiry is near |
| Client: browser, mobile, desktop, extension | uncaught errors by place, failed loads, slow screens, its version, the reference shown to the user | a new error cause; an error on a screen people need |
| Journey: steps a person takes to get what they came for | each step started and finished, by one id | steps start and never finish; the share that finishes falls |
| Sign-in and permission | outcome by code, lockouts, refusals | a burst of refusals; an operator's right was given or used unusually |
| Operator and agent actions on people's data or on production | who, what, which record by id, when, from where; kept apart, append-only | an action outside its usual hours or size |
| Message to a person: mail, push, chat | sent, delivered, bounced, refused, by kind | sending fails; bounces rise; more leave than a day ever needs |
| Release | version on every signal, start, end, outcome, who | it failed; a new error cause or a worse failed share after it |
| Running copy | the version running against the version released, per machine or session | an old copy still runs after the update's usual time |
| Decision the program takes: refuse, skip, choose, fall back, give up | what was decided and the reason code, with the inputs' ids and sizes | a fallback becomes the normal path |
| Answer of a model or a heuristic | validation result, repair, confidence or agreement, the user's correction or rating | corrections or repairs rise after a change |
| Figure shown to a person | what it was computed from, its span, what is missing | it disagrees with a second way of counting it, checked on a schedule |
| Work waiting on a person: approval, review, a full inbox | count and age of the oldest | the oldest is older than the owner accepts |
| The watching itself | lines, events and alarms dropped or refused, last signal per source, size against its limit | a source went silent; anything was dropped; the alarm path failed |

A connection to an outside service, a data feed or a store owes its own row and theirs, a signal both name recorded once. Its signals are placed on this project's side always, and on the other side too where the owner owns that code: an edit in another project, put to him in step 5's rulings and built only on his yes. An outside party's side is recorded from here alone.

A part that fits no kind gets a row of its own on the map: what a person would want to know about it, and when they must hear. A kind that proves missing here is reported in the reply, so the catalogue grows.

## The watch map

One file, always in the project, since it holds no private figure: `<the project's design-doc directory, else docs/design>/observability/watch-map.json`, read by people, agents and the standing check. `lists` keeps the command that finds each kind's parts, a list read from traffic under a key of its own; `connections` joins two ends by name, with `signals` and `speaks_up` as a part has them. A gap the owner accepts stays a gap and gains `ruled`, his reason with its date. Shortened, for an invented invoicing product:

```json
{
  "lists": {
    "asker": "billing keys --names",
    "asker, from traffic": "billing requests --by asker",
    "background job": "billing jobs --names",
    "queue": "none: grep -iE 'kafka|amqp|celery' poetry.lock compose.yaml"
  },
  "parts": [
    {
      "part": "invoice.send",
      "kinds": ["background job", "message to a person"],
      "where": "worker/invoice.py:send",
      "signals": {
        "outcome": { "state": "seen", "at": "worker/invoice.py:send", "read_with": "billing trace <id>", "seen_on": "2030-01-15" },
        "bounced": { "state": "gap", "why": "the mail provider's bounce callback is not received" },
        "waited for": { "state": "not needed", "why": "it starts at once" }
      },
      "speaks_up": {
        "it failed for good": { "state": "claimed", "alarm": "invoices-stopped" },
        "bounces rise": { "state": "gap", "why": "no bounce is recorded", "ruled": "2030-01-10: ten customers, all known by phone" }
      }
    }
  ],
  "connections": [
    {
      "from": "invoice.send",
      "to": "mail provider",
      "direction": "out",
      "signals": {
        "answered": { "state": "seen", "at": "worker/mail.py:post", "read_with": "billing ask --source mail-provider --by outcome", "seen_on": "2030-01-15" },
        "lost": { "state": "gap", "why": "the provider's own count is not read" }
      }
    }
  ]
}
```
