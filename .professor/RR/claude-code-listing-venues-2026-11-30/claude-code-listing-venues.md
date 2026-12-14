# RR — Where to list Professor, its Claude Code plugins and harvester's MCP server

Question: Goal: find every place worth listing Professor and its Claude Code plugins, so the owner can introduce them to the world. Return a ranked venue table and save the full report. (Full brief: Professor at github.com/rezzminator/professor plus plugin repos handoff-compaction, cache-live-control, auto-effort, tool-visibility-controller, rule-control, flights, callmeter, engine-sync, harvester; all venue kinds; reading only; rank by reach x fit; dead venues apart.)

## Answer

The highest-reach venue is Anthropic's own plugin directory. [Anyone on a paid Claude plan can submit](https://claude.com/docs/directory/publish), and a listing shows up in Claude's apps. Harvester's MCP server has to go in as a plugin bundle there, because [the directory no longer accepts local MCP servers packaged as desktop extensions (MCPB)](https://claude.com/docs/directory/publish). Next comes the 59k-star [hesreallyhim/awesome-claude-code](https://github.com/hesreallyhim/awesome-claude-code), which takes entries only through its [web issue form ("Do not open a PR. Just fill out the form.")](https://github.com/hesreallyhim/awesome-claude-code/blob/main/CONTRIBUTING.md). After that: Show HN and the Claude-focused subreddits for Professor itself, and [punkpeye/awesome-mcp-servers](https://raw.githubusercontent.com/punkpeye/awesome-mcp-servers/main/CONTRIBUTING.md) for harvester, whose [Glama listing (A4.5/5.0)](https://glama.ai/mcp/servers/rezzminator/harvester) already meets that list's Glama gate.

Already listed:
- [claudepluginhub (all ten repos)](https://www.claudepluginhub.com/plugins/rezzminator-auto-effort-plugins-auto-effort)
- [awesomeclaudeplugins.com (Professor, harvester and six plugins)](https://awesomeclaudeplugins.com/rezzminator/professor)
- [Glama (harvester)](https://glama.ai/mcp/servers/rezzminator/harvester)

None of the curated awesome lists or reviewed directories that were checked lists any of them.

## Ranked venue table (reach x fit; live venues only)

| # | Venue | Kind | Reach (as quoted) / last activity | Fits | Route and requirements | Listed? |
|---|---|---|---|---|---|---|
| 1 | [Anthropic plugin directory](https://claude.com/docs/directory/publish) (claude.ai/directory) | Official in-app directory | Listings appear in every Claude app; 547 plugins on [claude.com/marketplace/plugins](https://claude.com/marketplace/plugins) (unquoted) | Every plugin; harvester only inside a plugin bundle | Developer portal claude.ai/directory/manage. Plan "Pro, Max, Ultra, Team, or Enterprise. Free accounts can't submit". Repo "must be public before the listing goes live". Automated scan plus human review of a new listing. Desktop extension (MCPB) listings are no longer accepted | Not in the community mirror's visible folders ([claude-plugins-community](https://github.com/anthropics/claude-plugins-community)); portal not checked |
| 2 | [hesreallyhim/awesome-claude-code](https://github.com/hesreallyhim/awesome-claude-code) | Awesome list | 59,079 stars, pushed 2026-11-30 (API) | Professor, then each plugin | Web issue form only, one resource at a time. Eligibility "Be at least 14 days old (14 days since first commit on default branch)" plus active development, or "Have at least 100 stars" ([CONTRIBUTING](https://github.com/hesreallyhim/awesome-claude-code/blob/main/CONTRIBUTING.md)). Professor passes the age path (created 2026-04-25). There is no Plugins category; relevant categories include Agent Orchestration, Usage & Cost, Memory & Context Persistence | No |
| 3 | r/ClaudeAI / r/ClaudeCode | Subreddits | 1,321,054 / 515,685 subscribers (Arctic Shift archive copies 2026-11-28/29, unquoted live) | Professor; individual plugins | r/ClaudeCode: "Simple project sharing belongs in the weekly showcase thread" ([archived rules 2026-08-05](https://old.reddit.com/r/ClaudeCode/about/rules)). r/ClaudeAI rule 7: built with Claude by you, "free to try", OP karma > 50 ([archived rules 2026-08-23](https://old.reddit.com/r/ClaudeAI/about/rules)) | n/a |
| 4 | [Show HN](https://news.ycombinator.com/showhn.html) | Launch venue | Hacker News front page (no figure) | Professor (Go CLI); a plugin only as its own post | "Show HN is for something you've made that other people can play with"; "ideally without barriers such as signups or emails"; "Don't post landing pages"; upgrades "generally aren't substantive enough" | n/a |
| 5 | [punkpeye/awesome-mcp-servers](https://github.com/punkpeye/awesome-mcp-servers) | Awesome list (MCP) | 98,663 stars, pushed 2026-11-30 (API) | harvester | One-line PR. "PRs must include a backlink to your https://glama.ai/mcp/servers MCP server listing"; "Backlinks are checked before merging" ([CONTRIBUTING](https://raw.githubusercontent.com/punkpeye/awesome-mcp-servers/main/CONTRIBUTING.md)). In a Sep 2026 PR thread the bot asked for a claimed Glama server with a quality score and a Glama score badge, and the PR was closed after 30 days idle ([PR #13404](https://github.com/punkpeye/awesome-mcp-servers/pull/13404)). Legend marks for harvester: Go, local | No (full-file grep) |
| 6 | Claude Discord / OpenCode Discord | Community | "approximate_member_count":143541 ([Claude](https://discord.com/api/v9/invites/anthropic?with_counts=true)); 100029 ([OpenCode](https://discord.com/api/v9/invites/opencode?with_counts=true)) | Professor; engine-sync (OpenCode) | Claude guild description "Share what you're building". Showcase channel rules not found | n/a |
| 7 | [Glama](https://glama.ai/mcp/servers) | MCP directory | 133,397 servers (page, 2026-11-30) | harvester | Already listed. Claim through a root `glama.json` with `maintainers` ([Glama blog](https://glama.ai/blog/2025-07-08-what-is-glamajson)); harvester's repo has one ([glama.json](https://raw.githubusercontent.com/rezzminator/harvester/main/glama.json)) | **Yes**: "Harvester by rezzminator", TDQS A4.5/5.0, scored 2026-11-29 ([page](https://glama.ai/mcp/servers/rezzminator/harvester)). An older "Professor' Harvester" listing is marked deprecated ([page](https://glama.ai/mcp/servers/rezzminator/professor)) |
| 8 | [Official MCP Registry](https://registry.modelcontextprotocol.io/v0/servers?search=harvester) | MCP registry (feeds other clients) | 53,541 servers per a third party ([apideck](https://www.apideck.com/blog/mcp-server-directories), unverified) | harvester | `mcp-publisher` with `server.json` under the `io.github.<user>/` namespace. A Go binary has to ship as MCPB: "MCPB artifacts hosted via GitHub or GitLab releases", URL "MUST contain the string "mcp"", with `fileSha256`. "currently in preview" ([package types](https://raw.githubusercontent.com/modelcontextprotocol/registry/main/docs/modelcontextprotocol-io/package-types.mdx)) | No (30 search hits, none ours) |
| 9 | [claudepluginhub.com](https://www.claudepluginhub.com/) | Plugin directory | "128,923plugins indexed" | All ten | "Paste a public GitHub repository URL"; "Public plugins with a valid manifest are also found automatically"; sign in to submit ([submit page](https://www.claudepluginhub.com/tools/submit-plugin)). Claiming is free and links you as owner within an hour ([claim](https://www.claudepluginhub.com/tools/claim)) | **Yes**, all ten, each "Owner not verified" (e.g. [auto-effort](https://www.claudepluginhub.com/plugins/rezzminator-auto-effort-plugins-auto-effort), [professor](https://www.claudepluginhub.com/plugins/rezzminator-professor-plugins-professor-plugins-professor)) |
| 10 | [andyrewlee/awesome-agent-orchestrators](https://github.com/andyrewlee/awesome-agent-orchestrators) (+ agent-orchestrators.com, 365 tools) | Awesome list | 2,509 stars, pushed 2026-11-27 | Professor | PR "Add X to <Section>", one entry per PR. "at least 5 GitHub stars and signs of life" ([CONTRIBUTING](https://raw.githubusercontent.com/andyrewlee/awesome-agent-orchestrators/main/CONTRIBUTING.md)). Professor has 9 stars | No |
| 11 | [tensorchord/Awesome-LLMOps](https://github.com/tensorchord/Awesome-LLMOps) | Awesome list | 5,985 stars, last commit 2026-11-16 | Professor (Code AI); callmeter (Observability) | One PR per suggestion, alphabetical, `check-activity.py`; no star floor stated ([contributing](https://github.com/tensorchord/Awesome-LLMOps/blob/main/contributing.md)) | No |
| 12 | [jamesmurdza/awesome-ai-devtools](https://github.com/jamesmurdza/awesome-ai-devtools) | Awesome list | 4,002 stars; last commit 2026-06-29, pushed_at 2026-08-27 (DISPUTED, minor) | Professor (Multi-Agent Orchestration) | PR template: "developer tools exclusively"; general-purpose agents and frameworks excluded ([template](https://raw.githubusercontent.com/jamesmurdza/awesome-ai-devtools/main/.github/PULL_REQUEST_TEMPLATE.md)) | No |
| 13 | [claudemarketplaces.com](https://claudemarketplaces.com/submit) | Plugin/skill/MCP directory | "12,202 plugins" (homepage) | Professor marketplace repo; harvester | "Submitting is free." Priority review costs $9 and takes 24 hours or less. "Sign in with GitHub to submit." Accepts "a skill repo, an MCP server or a plugin marketplace repo" | No (searches for professor, harvester and five plugin names all miss) |
| 14 | [claudeai.directory](https://www.claudeai.directory/submit) | Skills/MCP directory | none stated | harvester | "Listing is free and there is no paid placement"; "Usually one to two days"; "MCP servers (the server's repo, remote or local)". "Plugins are listed from Anthropic's marketplace files and are not submitted here." | Not checked |
| 15 | [Picrew/awesome-agent-harness](https://github.com/Picrew/awesome-agent-harness) | Awesome list | 1,994 stars, pushed 2026-11-04 | Professor; handoff-compaction, cache-live-control (Context); rule-control, tool-visibility-controller (Guardrails); callmeter (Observability) | PR editing only `data/projects.yaml` with nine fields, including `summary_zh` (a Chinese summary). "No hard star threshold"; active within 12 months ([CONTRIBUTING](https://raw.githubusercontent.com/Picrew/awesome-agent-harness/main/CONTRIBUTING.md)) | No |
| 16 | [bradAGI/awesome-cli-coding-agents](https://github.com/bradAGI/awesome-cli-coding-agents) | Awesome list | 1,506 stars, last commit 2026-11-23 | Professor (Orchestrators & autonomous loops); plugins are a judgment call | PR. "Must have a CLI or terminal interface"; "read/write code or run commands autonomously"; sorted by stars ([README](https://raw.githubusercontent.com/bradAGI/awesome-cli-coding-agents/main/README.md)) | No |
| 17 | [ComposioHQ/awesome-claude-plugins](https://github.com/ComposioHQ/awesome-claude-plugins) | Awesome list | 2,010 stars, pushed 2026-11-05 | Plugins | PR (requirements not read in detail) | No (unquoted) |
| 18 | [claudecodemod.com](https://www.claudecodemod.com/submit) | Plugin/mod directory | Plugins shelf 40, Marketplaces 2,713 | Plugins; Professor marketplace; harvester (MCP shelf) | Email submission. "Six shelves take submissions: mods, skills, MCP servers, connectors, plugins, and marketplaces." "Every one needs a public repo … that shows how to install it." Paid fast path: "Listing within two business days: $29, once." | Not on the plugins shelf or the first 100 marketplaces; the site has no search route |
| 19 | [mcpservers.org](https://mcpservers.org/submit) | MCP directory (wong2 list) | none quoted | harvester | Form. "Free$ 0 - Review within 2 weeks." and "$ 39one-time review fee - Review within 24 hours." | No (site search) |
| 20 | [LobeHub MCP market](https://lobehub.com/mcp) | MCP marketplace | "Explore 132,645 MCP Servers" | harvester | `npx -y @lobehub/market-cli plugin submit <github url>` ([lobehub README](https://github.com/lobehub/lobehub)). Stdio rule and fee not found in an official source | No (404 on item page) |
| 21 | [MCP Market](https://mcpmarket.com/submit) | MCP directory | 58,101 servers (unquoted) | harvester | GitHub repo form. "$29 one-time", "Listed within 24 hours". Free queue unverified | No (the /server/harvester page is an unrelated Harvester HCI server) |
| 22 | [Product Hunt](https://help.producthunt.com/en/articles/479557-how-to-launch-a-product-on-product-hunt) | Launch venue | no figure | Professor | "You need a personal account. Company accounts can't post products." A new account waits "one week before you can post a product" or subscribes to the newsletter for immediate access ([access](https://help.producthunt.com/en/articles/481909-how-can-i-get-access-to-post)) | n/a |
| 23 | [The Rundown AI](https://www.therundown.ai/submit) | Newsletter / tool directory | "Join 3,500,000+ readers" | Professor | Free: recommend form or email support@therundown.ai. A paid "featured" route also exists | n/a |
| 24 | [QuesmaOrg/awesome-ai-tokenomics](https://github.com/QuesmaOrg/awesome-ai-tokenomics) | Awesome list | 224 stars, pushed 2026-11-26 | callmeter (Metering/Dashboards); handoff-compaction (Context Engineering); cache-live-control (Caching) | PR. Disclose self-submission, give a primary source for each claim, and the repo must be inspectable ([CONTRIBUTING](https://raw.githubusercontent.com/QuesmaOrg/awesome-ai-tokenomics/main/CONTRIBUTING.md)) | No |
| 25 | [RoggeOhta/awesome-codex-cli](https://github.com/RoggeOhta/awesome-codex-cli) | Awesome list | 592 stars, pushed 2026-09-06 | engine-sync (its Cross-Agent Tools section already lists Claude-to-Codex sync tools) | PR; "Be directly related to Codex CLI" | No |
| 26 | [pleasedodisturb/awesome-llm-token-optimization](https://github.com/pleasedodisturb/awesome-llm-token-optimization) | Awesome list | 126 stars, pushed 2026-11-29 | Professor only | CI rule "at least **2 contributors** _or_ more than **50 stars**", 30 days old, no "coordinated multi-entry self-promotion" ([CONTRIBUTING](https://github.com/pleasedodisturb/awesome-llm-token-optimization/blob/main/CONTRIBUTING.md)). Professor has 2 human contributors ([API](https://api.github.com/repos/rezzminator/professor/contributors)); callmeter and handoff-compaction have 1 each and fail | No |
| 27 | Other newsletters | Newsletter | [Changelog News](https://changelog.com/news) 27,950 subs, self-submission at /news/submit, no commercial products; [Console.dev](https://console.dev/) "30k+ subscribers", reviews 2–3 devtools a week; [Latent Space](https://www.latent.space/about) tips@latent.space; [Future Tools](https://futuretools.io/submit-a-tool) free form with an "Open Source" option; [The Anthropic Stack](https://theanthropicstack.substack.com/) "Over 23,000 subscribers", no route | Professor | As listed. [TLDR](https://tldr.tech/ai-instructions) ("more than 8 million subscribers") shows only a paid Advertise route | n/a |
| 28 | Smaller lists | Awesome lists | [loqimean/awesome-claude-code-hooks](https://github.com/loqimean/awesome-claude-code-hooks) 8 stars ("must be about Claude Code hooks specifically"); [ProdMoh/awesome-ai-cost-tracking](https://github.com/ProdMoh/awesome-ai-cost-tracking) 1 star ("The cost feature must be real and documented"); [jqueryscript/awesome-claude-code](https://github.com/jqueryscript/awesome-claude-code) 561 stars (rules "Under Construction"); [webfuse-com/awesome-claude](https://github.com/webfuse-com/awesome-claude) 1,734 stars, no CONTRIBUTING | callmeter, handoff-compaction, plugins | PR | No |

Venues that are reachable but need prerequisites:
- [Docker mcp-registry](https://github.com/docker/mcp-registry) (592 stars, pushed 2026-11-30) needs a Dockerfile for a local server, and harvester's repo has none ([Dockerfile 404](https://raw.githubusercontent.com/rezzminator/harvester/main/Dockerfile)).
- [awesome-opencode](https://github.com/awesome-opencode/awesome-opencode) (11,155 stars) has a ≥25-star gate.
- [awesome-go](https://github.com/avelino/awesome-go) (196,802 stars) needs `go.mod` at the repo root, which Professor does not have.
- [buildwithclaude](https://www.buildwithclaude.com/contribute) takes plugins only as a PR into davepoon/buildwithclaude under `plugins/<name>/`; no external-marketplace route is described.
- [There's An AI For That](https://theresanaiforthat.com/get-featured/) charges "$437" and requires "Your tool must not appear on any other platform before the launch."
- [Towards AI](https://towardsai.net) routes product promotion through sponsorship.
- [dev.to Show DEV](https://dev.to/t/showdev): "not overly corporate or salesy".
- r/LocalLLaMA: "The 1/10th rule" for self-promotion ([archive 2026-08-07](https://old.reddit.com/r/LocalLLaMA/about/rules)); "Posts must be related to Llama or the topic of LLMs".

### Dead or closed venues (listed apart)

- [ccplugins/awesome-claude-code-plugins](https://github.com/ccplugins/awesome-claude-code-plugins): 1,021 stars. Last merge 2026-08-12 (#329); PR creation is collaborators-only and issues are off.
- [anthropics/claude-plugins-official](https://github.com/anthropics/claude-plugins-official): 48.7k stars, alive. PRs are "not monitored" and `marketplace.json` "is being reduced to Anthropic's own plugins", so use route #1 instead.
- [appcypher/awesome-mcp-servers](https://github.com/appcypher/awesome-mcp-servers): archived 2026-08-01.
- [agarrharr/awesome-cli-apps](https://github.com/agarrharr/awesome-cli-apps): archived 2026-10-12.
- [subinium/awesome-claude-code](https://github.com/subinium/awesome-claude-code): pushed 2026-04-25; requires 1000+ stars.
- [travisvn/awesome-claude-skills](https://github.com/travisvn/awesome-claude-skills): pushed 2026-04-28.
- a-list-of-claude-code-agents: pushed 2025-11-10.
- [Meirtz/Awesome-Context-Engineering](https://github.com/Meirtz/Awesome-Context-Engineering): last commit 2026-05-28, and its route is papers only.
- [e2b-dev/awesome-ai-agents](https://github.com/e2b-dev/awesome-ai-agents): 31,122 stars; last commit 2026-08-21 (stale about 3 months); "only for AI assistants and agents".
- [PulseMCP](https://www.pulsemcp.com/servers?q=harvester): "New server submissions and listing changes are still paused".
- [Smithery](https://smithery.ai/future): proxy shut down 2026-10-31 and the site is now part of Arcade. No submit route was found.
- claudecodeplugins.dev: DNS fails (ENOTFOUND).

## Map by sub-area

### 1. Anthropic official routes (settled)
- The directory takes plugin bundles and remote MCP connectors from the portal at claude.ai/directory/manage. Paid plans only, and a person reviews each new listing ([publish](https://claude.com/docs/directory/publish)).
- "the directory no longer accepts local MCP servers packaged as desktop extensions (MCPB). To distribute a local MCP server through the directory, include it in a plugin bundle." This means harvester goes in as its plugin, not as an MCPB file ([publish](https://claude.com/docs/directory/publish)).
- "the first organization to submit a given repository folder holds that listing", so each plugin folder is its own submission ([publish](https://claude.com/docs/directory/publish)).
- The community marketplace mirror is read-only: "Pull requests opened directly against this repo are closed automatically" ([claude-plugins-community](https://github.com/anthropics/claude-plugins-community)).
- The claude.com/community "share your build" form is a spotlight, not a listing (unquoted).

### 2. Claude Code awesome lists (settled)
- hesreallyhim: route and gates are in the table, row #2. Each plugin needs its own form ("You may not recommend more than one resource at a time.", [CONTRIBUTING](https://github.com/hesreallyhim/awesome-claude-code/blob/main/CONTRIBUTING.md)).
- ComposioHQ/awesome-claude-plugins takes PRs; ComposioHQ's skills list has 80,662 stars (unquoted).
- VoltAgent awesome-claude-code-subagents has 26,860 stars and does not allow self-promotion (unquoted).
- jqueryscript's rules are "Under Construction".

### 3. Plugin directory websites (partial)
- Auto-indexed already:
  - claudepluginhub lists all ten repos ([submit page](https://www.claudepluginhub.com/tools/submit-plugin)).
  - awesomeclaudeplugins.com lists Professor, harvester, auto-effort, flights, engine-sync, handoff-compaction, callmeter and cache-live-control. rule-control and tool-visibility-controller return 404 there, for a reason no page states ([professor](https://awesomeclaudeplugins.com/rezzminator/professor), [rule-control 404](https://awesomeclaudeplugins.com/rezzminator/rule-control)).
- Submit-required: claudemarketplaces, claudecodemod, claudeai.directory (MCP only), buildwithclaude (PR into its repo). Routes are in the table.
- claude-plugins.dev returns HTTP 402 to every route, so listing status is unknown. Its repo README says it "automatically discovers and indexes all public Claude Code plugins" ([Kamalnrf/claude-plugins](https://github.com/Kamalnrf/claude-plugins), 566 stars).

### 4. MCP registries (partial)
- Harvester is listed on Glama only. It is NOT LISTED on the official registry, punkpeye, mcpservers.org, MCP Market, LobeHub, PulseMCP, Smithery or Docker (table).
- The old repo [harvester-web-mcp](https://github.com/rezzminator/harvester-web-mcp) says "No longer maintained" and should not be the one listed.
- Unsettled: whether Smithery takes new servers after 2026-10-31, and LobeHub's stdio rule and fee.

### 5. Adjacent awesome lists (partial)
- Routes are in the table (#10–#12, #15–#16, #24–#28).
- e2b's listing check covers only part of its README; it is out of scope anyway. Its framework redirect goes to [e2b-dev/awesome-ai-sdks](https://github.com/e2b-dev/awesome-ai-sdks) (1,244 stars, vendor SDKs, weak fit).

### 6. Launch, discussion, newsletters (partial)
- Discord counts were verified through Discord's invite API.
- Reddit rules were read only from archives: the live pages block both tools, and r/opencodeCLI (64,947 subscribers, archive) is unread.
- r/LocalLLaMA has 887,128 subscribers and r/ChatGPTCoding 412,221 (archive copies, unquoted live).
- Lobsters is invite-only (unquoted).

## Coverage

- Anthropic official routes (platform policy): settled; sub-rr/01-anthropic-official-routes.md, sub-rr/07-anthropic-routes-followup.md
- Claude Code awesome lists (open-source curation): settled; sub-rr/02-claude-code-awesome-lists.md, sub-rr/08-awesome-lists-followup.md
- Plugin directory sites (web directory operations): partial (claude-plugins.dev 402; claudecodemod has no search route); sub-rr/03-plugin-directory-sites.md, sub-rr/09-directory-sites-followup.md, sub-rr/13-directory-sites-r3.md, sub-rr/17-directory-sites-r4.md, sub-rr/21-directory-sites-r5.md
- MCP registries (MCP ecosystem tooling): partial (Smithery intake after 2026-10-31; LobeHub stdio rule and fee); sub-rr/04-mcp-registries.md, sub-rr/10-mcp-registries-followup.md, sub-rr/14-mcp-registries-r3.md, sub-rr/18-mcp-registries-r4.md, sub-rr/22-mcp-registries-r5.md
- Adjacent awesome lists (open-source curation): partial (e2b listing check incomplete); sub-rr/05-adjacent-awesome-lists.md, sub-rr/11-adjacent-lists-followup.md, sub-rr/15-adjacent-lists-r3.md, sub-rr/19-adjacent-lists-r4.md, sub-rr/23-adjacent-lists-r5.md
- Launch and newsletter venues (developer marketing): partial (live Reddit rules unreadable; r/opencodeCLI unread); sub-rr/06-launch-newsletter-venues.md, sub-rr/12-launch-venues-followup.md, sub-rr/16-launch-venues-r3.md, sub-rr/20-launch-venues-r4.md, sub-rr/24-launch-venues-r5.md

Digging ended: round ceiling reached

## Verification

43 facts were checked on 12 pages: claude.com directory publish; hesreallyhim CONTRIBUTING; punkpeye CONTRIBUTING; the Glama harvester page; the claudemarketplaces, claudecodemod and claudepluginhub submit pages; andyrewlee CONTRIBUTING; mcpservers.org submit; Show HN; MCP registry package types; claudeai.directory submit. All were confirmed. NOT ON PAGE: none. UNCHECKED: none.

One wording was corrected on check. hesreallyhim's 14-day age counts from "first commit on default branch", not from a first release.

## Rabbit holes left open

- claude-plugins.dev live listing and intake (HTTP 402 everywhere): dug, unsettled
- claudecodemod per-name listing check (no search route; /mcp and /skills shelves unread): dug, unsettled
- Smithery/Arcade new-server intake after 2026-10-31: dug, unsettled
- LobeHub local stdio eligibility and fee (publish guide behind sign-in): dug, unsettled
- Whether harvester can publish an MCPB release whose URL contains "mcp" for the official registry: undug (owner-side build question)
- Why awesomeclaudeplugins 404s rule-control and tool-visibility-controller: dug, unsettled
- Our listing status inside the claude.ai/directory portal: undug (needs a signed-in account)
- r/opencodeCLI rules and live r/LocalLLaMA and r/ClaudeCode rules: dug, unsettled
- TLDR free editorial intake (submissions@tldr.tech seen only in a LinkedIn snippet): dug, unsettled
- Showcase channel rules for the Claude and OpenCode Discords: dug, unsettled
- awesome-mcp-servers: whether a Glama backlink alone is enough or a claimed server plus a score badge is required (PR template unread): dug, unsettled
- Product Hunt eligibility rules for open-source and developer tools (Launch Guide unread): dug, unsettled
- Claude Code Masterclass audience (three inconsistent figures) and its "Leaderboard": dug, unsettled
- OsherElhadad/awesome-codex-cli is a fork of RoggeOhta's; the parent route applies: dug, settled for routing
