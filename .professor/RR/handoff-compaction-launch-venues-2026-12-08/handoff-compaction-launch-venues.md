# RR — Venues beyond the 2026-11-30 baseline to list, announce or feature handoff-compaction

Question: Goal: find every place, beyond those already in an earlier report, where the Claude Code plugin handoff-compaction can be listed, announced or featured, so its owner can run a full launch for it. Return a ranked venue table, saved as your usual report. (Full brief: product github.com/rezzminator/handoff-compaction, MIT; baseline claude-code-listing-venues-2026-11-30 excluded; areas: awesome lists, community sites, media, forums/X, writing venues; read only; per venue reach, last activity, quoted route, fit, listing check; dead venues apart; at most 3 rounds.)

## Answer

The new venues with the most reach that fit are mostly curated GitHub lists and plugin catalogues. The biggest is the 34.9k-star [davila7/claude-code-templates](https://github.com/davila7/claude-code-templates/blob/main/CONTRIBUTING.md), where plugins enter as mods and "Mods always get a maintainer's manual review because they run inside Claude Code." Next is [ai-boost/awesome-harness-engineering](https://raw.githubusercontent.com/ai-boost/awesome-harness-engineering/main/CONTRIBUTING.md), whose "Context Delivery & Compaction" section takes a PR for anything that "Addresses a specific harness problem". For announcements, [r/vibecoding](https://web.archive.org/web/20260823233415/https://old.reddit.com/r/vibecoding/about/rules/) (405,586 subscribers) and [r/LLMDevs](https://web.archive.org/web/20260716085605/https://old.reddit.com/r/LLMDevs/about/rules) (183,209; free open-source projects allowed) are the largest communities not in the baseline. For a written design piece, [Level Up Coding](https://levelup.gitconnected.com/how-to-get-published-on-gitconnected-dac547ef556b) is the one outlet that names "Launching a new service or open source library" as a topic. Every new venue checked lacks handoff-compaction, and the product has 0 stars ([API](https://api.github.com/repos/rezzminator/handoff-compaction)). That blocks the traction-gated lists ([kyrolabs](https://raw.githubusercontent.com/kyrolabs/awesome-agents/main/CONTRIBUTING.md), [wshobson](https://github.com/wshobson/agents)) for now.

## Ranked venue table (new venues only; reach x fit; live)

Reach and dates are as quoted, read on 2026-12-08 unless marked otherwise. "Listed?" says how the check was made.

| # | Venue | Kind | Reach / last activity | Route and rules (quoted) | Fit (angle) | Listed? |
|---|---|---|---|---|---|---|
| 1 | [davila7/claude-code-templates](https://github.com/davila7/claude-code-templates/blob/main/CONTRIBUTING.md) (aitmpl.com) | Claude Code component registry | 34.9k stars (topic page, approx.) | PR adding `cli-tool/components/mods/{category}/{name}/`. "Mods always get a maintainer's manual review because they run inside Claude Code." Run `claude plugin validate {category}/{name}` "Before opening the PR" | Plugin as a mod (productivity category) | No (README checked by the fetch model, unverified) |
| 2 | [ai-boost/awesome-harness-engineering](https://raw.githubusercontent.com/ai-boost/awesome-harness-engineering/main/CONTRIBUTING.md) | Awesome list | 5,325 stars, pushed 2026-12-08 ([API](https://api.github.com/repos/ai-boost/awesome-harness-engineering)) | "Addresses a specific harness problem"; "Open a pull request with a brief description of what you're adding and why."; format "`- [Title](URL) — 1–2 sentence note explaining why it's worth including.`"; excluded "Product marketing or announcement posts without technical substance." No star floor | "Context Delivery & Compaction" section (43 entries, including the Claude Code compaction explainer and Vis) | No (section read in full) |
| 3 | [walkinglabs/awesome-harness-engineering](https://github.com/walkinglabs/awesome-harness-engineering) | Awesome list | "4.9k stars"; pushed 2026-11-09 | README: "Contributions are welcome." Its CONTRIBUTING rule is unverified (see Verification) | "Context, Memory & Working State" section | No (README grep) |
| 4 | [r/vibecoding](https://web.archive.org/web/20260823233415/https://old.reddit.com/r/vibecoding/about/rules/) | Subreddit (+ [Discord](https://discord.com/api/v10/invites/vibecoding?with_counts=true), 14,201 members) | 405,586 subscribers (Arctic Shift record 2026-11-29) | Rule 2: "All vibe coding startups must first submit their tool for mod approval via the Vibe Coding Community on X.com." Rule 3: posts "must include educational content explaining how you built it" (archive 2026-08-23) | Build-story post. Whether rule 2 covers a free plugin is unsettled | n/a |
| 5 | [r/LLMDevs](https://web.archive.org/web/20260716085605/https://old.reddit.com/r/LLMDevs/about/rules) | Subreddit | 183,209 subscribers (Arctic Shift 2026-11-28) | Rule 5: advertising allowed if "Must be FOSS-licensed OR meet all three…". Rule 10 bans "failing to mention your affiliation" (archive 2026-07-16) | MIT passes rule 5; disclose authorship | n/a |
| 6 | [Level Up Coding](https://levelup.gitconnected.com/how-to-get-published-on-gitconnected-dac547ef556b) | Medium publication | none quoted | "Email submit@gitconnected.com with a link to your story."; "We allow you to promote your own blog or services in the article as long as you do so in a tasteful and transparent manner."; topic "Launching a new service or open source library" (2018 article, archive 2026-12-07) | Launch post | n/a |
| 7 | [In Plain English](https://plainenglish.io/write-for-us) | Publication network | "Each month, In Plain English receives 3,500,000 views from over 200 countries." | "You may include a call-to-action at the end for your newsletter, a free service, or open source project."; "We recommend at least 1,000 words, and preferably 1,500 or more"; topic "Artificial intelligence and modern AI tooling". Sign-in showed "Sign-in is not configured" at capture | Design essay with a CTA | n/a |
| 8 | [AI Advances](https://aiadvances.org/write-for-ai-advances-1c617ad8b28a) (+ Briefs) | Medium AI publication | "acceptance rate of approximately 12% in August 2025" | "Simply follow the publication you want to submit to on Medium."; "Your story is not written to hype up a product or company."; "we don't welcome any texts created by Large Language Models"; link to "your website, book or other project" allowed (archive 2026-12-03) | Design essay, not a launch post | n/a |
| 9 | [Towards Data Science](https://towardsdatascience.com/submissions/) | Publication | reach unverified | "Send us your article using our submission form."; "[TDS] is not your personal blog"; avoid CTA buttons ([guidelines](https://towardsdatascience.com/submission-guidelines/), archive 2026-11-12) | AI-engineering essay, tool as reference | n/a |
| 10 | [InfoQ](https://www.infoq.com/guidelines/) | Publication | "only about 10% of the articles submitted make it to publishing" | "marketing-free content"; "written entirely by AI is strictly prohibited"; "exclusive publishing rights for a 4-week period" | Senior design essay | n/a |
| 11 | [claudemarketplace.net](https://www.claudemarketplace.net/submit) | Claude Code directory | "150,000+monthly visitors" (homepage, unquoted in check) | "Every submission is reviewed by hand."; "Usually within two business days."; Type field skill / MCP server / marketplace / tool; "We check that it installs, that it does what it says"; open to "individual developers, open source maintainers, and companies"; no fee stated | Listing as a single-plugin marketplace | No ([search](https://www.claudemarketplace.net/search?q=handoff-compaction): "No results for "handoff-compaction"") |
| 12 | [karanb192/awesome-claude-code-mods](https://raw.githubusercontent.com/karanb192/awesome-claude-code-mods/HEAD/contributing.md) (mods.aidojo.si) | Auto-scanned mod catalogue | 1,137 stars, pushed 2026-12-08; "Last scanned 2026-12-01" | "A daily scan searches GitHub code for repositories that mention `CLAUDE_CODE_ENABLE_FUNCTION_HOOKS`"; "The scan counts a plugin as a mod when a hooks file Claude Code loads for it lists modules"; fallback "Add your `owner/repo` to `data/seeds.txt`…"; a Featured nomination issue form | Both scan triggers are in the product (`hooks/hooks.json` with `modules`, README names the env var) | Not in the top 100 shown; index unverified |
| 13 | [hashgraph-online/awesome-ai-plugins](https://raw.githubusercontent.com/hashgraph-online/awesome-ai-plugins/HEAD/CONTRIBUTING.md) | Awesome list | 1,141 stars, pushed 2026-12-08 | PR; "it must establish a normalized score of at least 75 before merge"; "An unavailable score blocks merge" (`pipx run plugin-scanner lint .`) | General AI-plugin list | No; score not run |
| 14 | [RUC-NLPIR/Awesome-Long-Horizon-Agents](https://raw.githubusercontent.com/RUC-NLPIR/Awesome-Long-Horizon-Agents/main/CONTRIBUTING.md) | Awesome list | 884 stars, pushed 2026-12-07 | "Papers, systems, benchmarks, and resources"; PR with section; "For larger changes, please **open an Issue first**." | Harnesses → "Context and Memory" (whether a plugin counts as a "system" is unstated) | No |
| 15 | [TeleAI-UAGI/Awesome-Agent-Memory](https://github.com/TeleAI-UAGI/Awesome-Agent-Memory) | Awesome list | "751 stars", pushed 2026-12-08 | "Feel free to open an issue or submit a pull request to add papers, fix links"; "Products with fewer than 100 stars sit in a collapsed **Emerging projects** section" | Memory tooling | No (first 100k of 158k chars grepped) |
| 16 | [yzfly/awesome-context-engineering](https://raw.githubusercontent.com/yzfly/awesome-context-engineering/main/CONTRIBUTING.md) | Awesome list | 236 stars, pushed 2026-11-14 | "Open a Pull Request with a short description of what you added and why it belongs."; add to "both `README.md` (English) and `README_CN.md` (Chinese)"; "**High quality** — well-known, actively maintained, or otherwise valuable" | "Memory & Compression" already lists Claude Code plugins (elephant, Next Context, lcc) | No (raw README grep) |
| 17 | PlugMyPlugin ([contest](https://plugmyplugin.com/contest)) | Weekly community vote | vote counts 0–3 per entry (results 2026-12-06) | Home page: "We use GitHub to filter out bots and fakes." The submit rule and next-contest date were NOT ON PAGE at check (see Verification) | Weekly showcase; a compaction peer (morph-compact) has entered | Not checked |
| 18 | [Latent Space Discord](https://latent.space/p/community/) | Discord | approximate_member_count 15224 (Discord API) | No project-sharing rule found | Context-engineering audience | n/a |
| 19 | [Practical AI](https://practicalai.show/guests/suggest) | Podcast | "Weekly since 2018 · 383 episodes" | "Suggest a guest"; episode ideas via /contact | Guest pitch on the design | n/a |
| 20 | [AI Tinkerers](https://aitinkerers.org/p/what-makes-a-great-demo-at-ai-tinkerers) | Meetup demos | chapters worldwide (no figure) | "No pitching! Focus on enabling fellow builders…"; "Aim for a concise 5-minute presentation."; open-source protagonists "are always exciting!" | Live builder demo | n/a |
| 21 | [ClaudeCode Discord](https://discord.com/api/v10/invites/4QbtMRErUc?with_counts=true) (r/ClaudeCode's server) | Discord | approximate_member_count 5678 | "share projects, swap workflows, and help each other." (guild description); channel rules unread | Claude Code users | n/a |
| 22 | [tonsofskills.com](https://github.com/jeremylongshore/tons-of-skills-marketplace/blob/main/.github/CONTRIBUTING.md) (tons-of-skills-marketplace) | Plugin marketplace | "Installs 428 plugins 355 agents" (site, unquoted in check) | "Every plugin/source submission starts as a GitHub issue"; own-repo plugins registered as an external source (snippet, unquoted); "Reviews are typically completed within 48 hours." Needs README, LICENSE, `plugin.json`, a rubric score | Listing | Not checked |
| 23 | [claudeskills.info](https://claudeskills.info/plugins) | Auto-indexed catalogue | "6,365 indexed plugins and 550 marketplaces" | No plugin submit route: it "scans public GitHub for plugin manifests, ranks what it finds by stars." | Passive listing | No ([API](https://claudeskills.info/api/v1/search?q=handoff-compaction): "total":0) |
| 24 | [Hacker News](https://news.ycombinator.com/newsguidelines.html), own write-up (not Show HN) | Forum | front page | "It's ok to post your own stuff part of the time, but the primary use of the site should be for curiosity." | Design write-up. The topic is crowded with compaction Show HNs (Savepoint, Handoff) | n/a |
| 25 | Small lists: [Wellux/awesome-coding-agents](https://raw.githubusercontent.com/Wellux/awesome-coding-agents/main/CONTRIBUTING.md) (3 stars); [congvmit/awesome-llm-token-reduction](https://raw.githubusercontent.com/congvmit/awesome-llm-token-reduction/main/CONTRIBUTING.md) (12); [mnemoverse/awesome-agent-memory](https://github.com/mnemoverse/awesome-agent-memory) (69); [jvidal86/awesome-claude-code-memory](https://github.com/jvidal86/awesome-claude-code-memory) (6) | Awesome lists | as given | Wellux: "Open an issue with the template **New pick**, or a pull request…"; "Its repo is public, with a clear license."; "no self-promotion without disclosure". congvmit: one strong signal, e.g. "Actively maintained (commit or release within ~12 months)". mnemoverse: "One entry per pull request". jvidal86: "Add a project (include: repo link, storage approach, key innovation)" | Cheap and low-reach. Wellux lists fast-jev-compaction; congvmit lists claude-rolling-context (peers) | No (README greps) |
| 26 | [DZone](https://dzone.com/articles/dzones-article-submission-guidelines) / [KDnuggets](https://www.kdnuggets.com/news/submissions.html) | Publications | KDnuggets "over 800,000+ unique monthly visitors in 2021" (archive 2024-02-01) | DZone: "does not accept contributor articles created with advertising or promotional intent"; "approximately 30 business days". KDnuggets: "should not promote one particular product"; bans LLM-written text | Essay only; a launch post is refused | n/a |
| 27 | [aifordevelopers](https://aifordevelopers.substack.com/) | Newsletter | "Over 51,000 subscribers." | [contribute page](http://aifordevelopers.org/page/contribute): "Interested in being featured or collaborating with us?" (email obfuscated) | Weekly dev-tools roundup; no Claude Code plugin precedent seen | n/a |
| 28 | [claudecodehq.com](https://www.claudecodehq.com/advertise) | Claude Code playbook hub | "26.8K monthly visitors" (Sep 29–Oct 29, 2026) | "Submitting a playbook is free and always will be." A plugin is not a stated playbook format. Paid Tool Listing $199 ($149 founding price) | Weak free route; a paid route exists | Not checked |
| 29 | [claude-showcase](https://claude-showcase.vercel.app/submit) | Community gallery | none | Form: "Share your Claude Code project with the community." Requires a School field and a 50–250 character description | Low reach | n/a |
| 30 | [Lobsters](https://lobste.rs/about) | Forum | invite-only | "self-promo should be less than a quarter of one's stories and comments in the last year." | Hard to reach without an invite | n/a |

Downstream or gated venues, which open only after another listing or more traction:
- [rdmgator12/awesome-claude-plugins](https://raw.githubusercontent.com/rdmgator12/awesome-claude-plugins/HEAD/CONTRIBUTING.md) (21 stars): "Only add plugins that are publicly listed at claude.com/plugins." It runs a Plugin of the Week, so it follows the baseline's Anthropic directory listing.
- [kyrolabs/awesome-agents](https://raw.githubusercontent.com/kyrolabs/awesome-agents/main/CONTRIBUTING.md) (3,038 stars, pushed 2026-12-03): excludes a "brand new repo without demonstrated traction". It already lists Claude Code plugins under Software Development and Memory. Hold until the product has stars.
- [wshobson/agents](https://github.com/wshobson/agents) (43.4k): wants "a demonstrably maintained project with real adoption (not a v0.x repo created weeks ago)" and states "Undisclosed hooks are grounds for closing the PR."
- [wh000wh000/awesome-claude-mods](https://raw.githubusercontent.com/wh000wh000/awesome-claude-mods/HEAD/README.md) (428 stars): auto-built, no intake route stated. "Every entry here shows evidence of using the capability Claude Code gained in 2.1.287." It lists another self-compaction mod.
- [numman-ali/n-skills](https://github.com/numman-ali/n-skills) (1.1k): "Open an issue with your skill details", then external repos "via sources.yaml". It is skill-first.

Addenda to baseline venues (new facts only):
- r/ClaudeCode: the weekly thread says "Quick project drops and simple self-promotion belong in this thread." A standalone post takes the "Built with Claude Code" flair when it has "enough substance for a proper write-up" ([thread, Arctic Shift 2026-12-08](https://www.reddit.com/r/ClaudeCode/comments/1yf0ytf/weekly_showcase_thread_what_are_you_building_with/)).
- claude.com/community: "Share projects you've built with Claude to be considered for a feature on Claude's social channels or marketing." The page lists 33 countries and 67 cities ([page](https://claude.com/community)).

## Map by sub-area

### 1. Context-engineering, memory and harness lists (open-source curation)
- The best section fits are ai-boost "Context Delivery & Compaction", walkinglabs "Context, Memory & Working State", yzfly "Memory & Compression", RUC-NLPIR "Context and Memory" and TeleAI's Emerging projects. Routes are in the table, rows #2, #3, #14–#16.
- Competing compaction plugins already listed: fast-jev-compaction ([Wellux](https://raw.githubusercontent.com/Wellux/awesome-coding-agents/main/README.md)) and claude-rolling-context (congvmit).
- Gated out at 0 stars: [yenanjing](https://github.com/yenanjing/awesome-harness-engineering) ("at least 1,000 stars"), kyrolabs (traction).

### 2. Claude Code plugin repos and catalogues (package-ecosystem curation)
- Rows #1, #12, #13 and #17, plus the gated list above.
- Precedent: [karanb192/claude-code-hooks](https://github.com/karanb192/claude-code-hooks) (593 stars) lists an unimplemented "context-snapshot | PreCompact | Preserve context before compaction" idea, the gap this plugin fills. Its route is in-repo only.
- [rohitg00/awesome-claude-code-toolkit](https://github.com/rohitg00/awesome-claude-code-toolkit) (2.9k) takes `plugins/<plugin-name>/` PRs but was last pushed 2026-05-12, so it is stale.

### 3. Community sites and directories (web directory operations)
- Rows #11, #22, #23, #28 and #29. ClaudeLog has no submission route: "Want to contribute? Get in contact on Reddit!" ([contact](https://claudelog.com/contact)).
- [awesomeclaude.ai](https://awesomeclaude.ai/awesome-claude-code) mirrors hesreallyhim (baseline) and has no route of its own.

### 4. Newsletters, podcasts, YouTube (media editorial)
- Little new exists here. The Claude-specific weeklies have no submission route: [Skills Weekly](https://buttondown.com/skillsweekly) ("Weekly Claude tips, news, and the hottest plugins.", no route), [claudenotes](https://claudenotes.co/) and [claudemaster](https://claudemaster.net/weekly) (release news only), and the [claudemarketplace digest](https://www.claudemarketplace.net/digest) (no third-party plugins named).
- [Skills Weekly Rising Stars](https://skillsweekly.com/claude-code-plugins-skills-rising-stars/) does feature community plugins ("The fastest growing Claude Code plugins and skills."), with no route.
- IndyDevDan has "151K subscribers as of Dec 4, 2026" ([tracker](https://www.ytproanalytics.com/yt-stats/channel/UC_x36zCEGilGpB1m-V4gmjg)). No route was found and the channel page is UNREAD. Practical AI is row #19.

### 5. Forums and communities (community moderation)
- Rows #4, #5, #18, #20, #21, #24 and #30.
- [r/AI_Agents](https://web.archive.org/web/20260728000000/https://old.reddit.com/r/AI_Agents/about/rules) wants project links in its weekly thread: "Put your links in the comments, not the posts" (archive 2026-07-28; URL unquoted, so treat as unverified).
- No X or Bluesky account was found that features community Claude Code tools: NOTHING FOUND.

### 6. Writing venues (technical publishing)
- Rows #6–#10 and #26. Only Level Up and In Plain English allow own-project promotion. AI Advances, TDS, InfoQ, DZone and KDnuggets want a non-promotional essay, and several bar LLM-written text.

## Coverage

- 1 Context-engineering lists (open-source curation): partial (kyrolabs' traction bar undefined; RUC "system" scope unstated); sub-rr/01-context-eng-lists.md, sub-rr/07-context-lists-r2.md, sub-rr/13-context-lists-r3.md
- 2 Claude Code plugin repos (package-ecosystem curation): partial (hashgraph score not run; wh000wh000 intake unknown; karanb192 index unverified); sub-rr/02-claude-code-repos.md, sub-rr/08-claude-repos-r2.md, sub-rr/14-claude-repos-r3.md
- 3 Community sites (web directory operations): partial (claudehub.fr UNREAD, HTTP 429); sub-rr/03-community-sites.md, sub-rr/09-community-sites-r2.md, sub-rr/15-community-sites-r3.md
- 4 Newsletters/podcasts/YouTube (media editorial): partial (YouTube channel pages UNREAD; no Claude weekly has a route); sub-rr/04-media-outlets.md, sub-rr/10-media-r2.md, sub-rr/16-media-r3.md
- 5 Forums/communities/X (community moderation): partial (r/ClaudeCode rules page, r/PromptEngineering, r/aipromptprogramming unread; r/vibecoding rule-2 scope unsettled); sub-rr/05-forums-communities.md, sub-rr/11-forums-r2.md, sub-rr/17-forums-r3.md
- 6 Writing venues (technical publishing): partial (Artificial Corner, Data Science Collective guidelines UNREAD); sub-rr/06-writing-venues.md, sub-rr/12-writing-r2.md, sub-rr/18-writing-r3.md

Digging ended: round ceiling reached (the user capped the run at 3 rounds)

## Verification

Facts on 12 pages were checked: ai-boost CONTRIBUTING, walkinglabs README, yzfly CONTRIBUTING, davila7 CONTRIBUTING, karanb192 contributing, plugmyplugin.com, claudemarketplace.net/submit, plainenglish.io/write-for-us, TeleAI README, claude.com/community, hashgraph CONTRIBUTING and Wellux CONTRIBUTING.
- NOT ON PAGE:
  - walkinglabs "Independent developers may submit an open-source project or original technical write-up" and its disclosure rule (not in the README; CONTRIBUTING.md unread by the check)
  - PlugMyPlugin's submit rule (`.claude-plugin/plugin.json`), "starting Mon, Dec 14" and "Sign in with GitHub to submit" (not on the homepage)
  - TeleAI's "primary purpose is memory" scope rule (only the first 100k characters were checked)
- Reworded on check: davila7's rule is "Mods always get a maintainer's manual review because they run inside Claude Code", not "Plugins are accepted as mods".
- UNCHECKED: none.

## Dead or closed venues

- [The New Stack](https://thenewstack.io/contributions/) guest bylines: "on pause" since July 17, 2026.
- The Pragmatic Engineer guest posts: "no longer accepting guest post pitches" (Aug 2026). A topic form remains, with "more than 1 million readers" (URL not recorded; unquoted here).
- AIE CODE Summit ([sessionize](https://sessionize.com/aiecode26)): "Call for Speakers is closed."
- [obra/superpowers-marketplace](https://github.com/obra/superpowers-marketplace): "we are not adding third-party plugin entries here."
- VoltAgent/awesome-agent-skills: "Brand new skills that were just created are not accepted." alirezarezvani/claude-skills: "No 3rd party promotion".
- [Better Programming](https://medium.com/better-programming/write-for-us-5c4bcba59397): archived 2025 page.
- jihoo-kim/awesome-context-engineering: pushed 2025-07-03, libraries only.
- yxf203/Awesome-Efficient-Agents and YerbaPage/Awesome-Agent-Context-Compression: papers only.
- Ben's Bites: paid placement only (about $150k for 6 months).
- ClaudeLog: no route (Reddit DM). The claudenotes, claudemaster and Skills Weekly newsletters have no route.
- karanb192/claude-code-hooks: in-repo hooks only.

## Rabbit holes left open

- claudehub.fr/en/resources listing and submit route (HTTP 429 on every tool): dug, unsettled
- PlugMyPlugin /submit rule and next contest window (homepage check failed to show them): dug, unsettled
- walkinglabs CONTRIBUTING self-submission and disclosure rule: dug, unsettled
- r/vibecoding rule 2 scope for a free open-source plugin (X community unreadable): dug, unsettled
- r/ClaudeCode own rules page; r/PromptEngineering and r/aipromptprogramming rules (a bot comment claims Sunday self-promotion): dug, unsettled
- IndyDevDan and Cole Medin contact routes (YouTube consent wall): dug, unsettled
- Artificial Corner and Data Science Collective guidelines; generativeai.pub; Towards Generative AI (2023 rules only): dug, unsettled
- hashgraph plugin-scanner score of the product: undug (owner-side run)
- karanb192 scan pickup after the 2026-12-08 push, and whether to add the `claude-code-mod` topic: dug, unsettled
- tonsofskills catalog presence and the exact own-repo submission sentence (snippet only): dug, unsettled
- Claude for Operators community submit ("best ones are featured in the weekly newsletter", snippet only): undug
- submitaitools.substack.com and aifordevelopers' advertise/RFP terms: undug
- An X post by trq212 (2026-10-01) on community plugins, and whether X or Bluesky accounts feature community tools: dug, unsettled
- Medium's call-to-action rule for distributed posts, which AI Advances and Level Up defer to: undug
- Breadcrumbs Discord (3,553 members) and Anthropic developer Discord posting rules: undug
