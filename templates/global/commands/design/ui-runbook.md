---
name: design:ui-runbook
description: Drafts the law screens follow — `/design:ui-runbook <project|surface>`, "write our design runbook", "set up UI tokens", before a redesign or a first screen; brownfield measures tokens, greenfield designs from brand inputs. Returns a draft `ui-design-runbook` skill, `ui-tokens` rule and open questions; edits no code. Tree layout and gates → /design:codebase.
argument-hint: <project|surface>
---

# UI Runbook

The draft is the law every UI change in the target is built against and every screenshot review is judged against, so each law reads as a check on a rendered screen. Values come from the project's code, or for a project with no UI yet from its brand inputs; every choice neither settles goes back to the caller as a question. Any stack, any number of surfaces; angle-bracket slots below are filled from the target, and no example value here belongs to any real project.

## Contents

1. Inputs
2. Procedure
3. The skill — `SKILL.md`
4. References — one per topic the project has
5. The rule — `ui-tokens.md`
6. Questions
7. Checks
8. Output and hand-off

## Inputs

- target: a project (every UI surface it ships) or one surface of it (an app, a marketing site, the email templates, a native client) — the same procedure over that surface's files; an existing runbook's other files stay as they are.
- mode: brownfield (a UI exists: measure it) or greenfield (none yet: design from the brand inputs).
- live tree, read from code, never from docs or memory: per surface its token home (CSS custom properties, a Tailwind `@theme` or config, a theme object), the config mapping tokens to classes, any JS mirror of the tokens, the component primitives, the lint rules on style literals, the brand assets (logo files, favicon, social card, email header), the email templates, and the stack (`package.json` or equivalent).
- brand inputs (greenfield, or what brownfield code leaves open): the product's name, its users and the decision each surface serves, logo files, brand colours, faces, references the owner names.
- an existing runbook or design doc: each ruling it records (a meaning, a stance, a law with its reason) is a settled input, never re-asked; each value it states is re-measured, and code wins.
- the owner: the answers to § Questions.

## Procedure

Brownfield runs steps 1–7; greenfield replaces steps 1–3 with step G.

1. Read the product. List every surface and, per surface, its token home, mapping config, JS mirror, primitives, lint rule and brand assets, by path (`git ls-files`). A surface with no token home is a finding, its literals the measure of step 2.
2. Measure the literals. Per surface, count style literals outside its token home per file: colour (`#[0-9a-fA-F]{3,8}\b`, `rgba?\(`, `hsla?\(`), length (`[0-9.]+px` in style props and stylesheets), arbitrary utility values holding a literal (`-\[[0-9#.]` — a `[var(--token)]` read is a token read), motion (durations and easings outside the motion tokens). The counts go to the reply and each reference's § Code not yet matching; the files the counts exempt by design (a categorical palette, logo geometry, geometry computed at runtime) go to the rule's exemptions.
3. Measure the floors. Compute every text/ground and mark/ground pair the palette declares, per theme, by the WCAG 2.2 relative-luminance formula in a scratch script outside the draft tree, never by eye; read the control heights per pointer, the breakpoints, the body text size and the smallest text size in use. A value with no source is `UNMEASURED — <what is missing>`.
4. Find the meanings. For each saturated hue, list its carriers (every file reading its token) and the state each carrier shows. The hue on the primary action, active states and logo is the brand hue, which is structure and claims nothing. A hue whose carriers show one state has that state as its meaning; a hue showing several, or none, becomes a question listing its carriers.
5. Fill the law set: § The skill's laws with the measured values. A default law the code breaks by drift stays law, its breaks listed under § Code not yet matching; one the code contradicts by design becomes a question.
6. Write the references, one per topic the project has (§ References); a topic it lacks is left out, never stubbed.
7. Write the rule with every glob matched against the tree (§ Checks `globs`).

G. Greenfield: design from the brand inputs and the stack — the brand hue as a ramp of steps (darkest to lightest) with roles mapped onto steps; neutrals with a slight bias toward the brand hue; a semantic set (success, warning, error) kept apart from the brand; meaning colours only for meanings the owner names; one face per job; a nested radius scale; a spacing scale on one base unit; a type scale holding the body and smallest sizes; motion duration and easing tokens; one token home per surface in the stack's native form. Each value an input does not fix is a recommendation carried as a question; the floors of step 3 are computed on the proposed palette all the same; the rule's globs name the directories the project's layout plans.

## The skill — `SKILL.md`

Written to `skills/ui-design-runbook/SKILL.md` in the draft by `/law:prompt` and `/law:description`, with exactly these sections. Values live in the references, so the file stays near 80 lines.

```markdown
---
name: ui-design-runbook
description: "MANDATORY — load before changing any UI surface (<surfaces>); <product>'s design law — craft bar, reading order, colour meanings, motion, shape, type, data views — with every token value in its references."
---

# UI design runbook

## The core law

<the owner's stance, three sentences at most: what the product earns trust through, how its surfaces look and move, the finish every surface reaches>

## Laws every UI change holds

- Colour is meaning. <brand hue> is structure and claims nothing. <one sentence per meaning colour: the one thing it means>. Success, warning and error say went well, take care, broke, and a re-palette leaves them untouched.
- Shape first, colour second: no state is told by colour alone.
- Motion: <stance — welcome or held to a minimum>. A change of view <glides | cuts>; <the model transition>. Ruled out: <motion with nothing to say>. Reduced motion always gets the still version: the end state at once, a pulse held still.
- Every chart names what it measures in plain words: quantity, unit and period ("<Quantity> — <unit> per <period>"); its scale note carries the unit; an aggregate states what it left out.
- An error never renders as absence: a failed source shows an error banner with Retry and a hatch where its data would be, its figures read "—"; true absence is a calm empty state.
- Text holds 4.5:1 contrast against its ground, non-text marks and focus rings 3:1 (WCAG 2.2 AA); touch targets keep 44 px under <phone breakpoint> px and on coarse pointers.
- Body text is <body> px and the smallest text anywhere <smallest> px, both type-scale tokens ([typography.md](references/typography.md)).
- Every style value is a token from its surface's token home, never a local literal: homes, exemptions and the add-a-token-first step in `.claude/rules/ui-tokens.md`.

## Reading order: decide for the reader

- Layout, reading order, default sort and default view are decided for the reader, with few settings.
- One entry point per screen, read order equal to importance; at most three visible levels per region, each step down by one channel (size, weight or colour).
- Detail comes by level: overview to detail to source, each level opened by a click with a labelled way back.
- At most one fold per screen, its state visible and keyboard-reachable; nothing that needs action sits inside it.
- <only where the product shows generated or inferred claims: each claim keeps its source beside it, and nothing on the source row says the claim is right>

## The craft bar

Every UI change, however small:

- Before the first edit, name what <the user> decides or does once this screen has done its job, and design toward that.
- Design from the real data: its field shapes and volumes (the longest name, zero items and the largest real count, a missing optional field), never invented sample content.
- Every state a user can reach is finished to the level of the best one: first visit and hundredth, loading, empty, error, partial, edge values, the longest name, the narrowest supported width, coarse pointer, <each theme>, reduced motion, keyboard and screen reader, every frame of a transition.
- The weakest state is the screen's level, so the next hour goes there.
- Judge it on the rendered screen, never on the source.
- Every encoding names itself, so no one asks what they are looking at.

Fixed under any ambition: the colour meanings, error versus absence and the contrast floors. No decoration claims something the data does not hold.

## References

Read the one that owns the value you need; each states current code and names where code still differs from the law.

| Topic | File | Covers |
| --- | --- | --- |
| <topic> | [<file>](references/<file>) | <what it holds> |

The `documenter` agent writes `references/`; this file is `pcm`'s.
```

The closing ownership line stays only where the project runs those agents; elsewhere it names whoever the owner assigns.

## References — one per topic the project has

Each is written to `skills/ui-design-runbook/references/`: current-state, values with their token names and homes, a contents list above 100 lines, and, brownfield, a closing `## Code not yet matching` (numbered, each line naming the file that still differs) where step 2 or 3 found drift.

- `palette.md`: where a colour is declared and the drift gate holding its copies equal (or none); the brand ramp, step by step (token, value, typical use); roles mapped to ramp steps; surfaces, ink and borders per theme; the on-dark set; the semantic set, never re-paletted.
- `<meaning>.md`, one per meaning colour with carriers to list: its definition (the one meaning; the token and value on every surface), its form rule (the object it may colour — a dot, a stripe, a row — and never a tint, a button or body text), every carrier by file, where it never appears, its reduced-motion form where it moves.
- `typography.md`: the faces and each one's job; loading; font tokens; the heading base; the type-scale tokens with the body and smallest sizes; labels and eyebrows; figures (tabular, in a line of text); the email fallback stacks.
- `shape-and-layout.md`: radii as a nested scale (an inner radius always smaller than the one around it); the spacing scale; the touch floor and control heights per pointer; depth, one shadow per layer, glow only where it means a position; lines (a hairline separates, a thicker line points, the one focus mark); breakpoints and shell measures.
- `motion.md`: duration and easing tokens and their JS mirror; the model transition every view change follows; the sanctioned loops; the reduced-motion still version of each; performance targets (composited `transform` and `opacity`, no layout read in a writing frame, the frame rate at the real data's volume).
- `data-views.md`: the anatomy top to bottom; the stat line; chart naming; the state glyph table (state · shape · colour); the legend drawn by the same component as the marks; hover and focus readouts; keyboard; error versus absence as drawn; motion on a data view.
- `logo.md`: the mark's geometry (measured constants, re-measured when face, weight or tracking change); its colours; every drawing of it (app, site, favicon, social card, email header) and the sizes in use.
- `email.md`: the template paths; tokens as the literals the layout's one style block holds (mail clients read no CSS variables); the rules (one button per notice, which colours never appear, heading fallbacks); the test pinning the layout.
- `<surface>.md`, one per app or site: token plumbing (home → class mapping → JS mirror) and the lint rule; the primitives with their variants and states; shell measures; patterns this surface alone has.
- `sources.md`: code as the source of truth; each design canvas or design doc with its status (shipped, superseded, historic) and each stale one with the values it still gets wrong; the palette and token tooling commands.

## The rule — `ui-tokens.md`

Written to `rules/ui-tokens.md` in the draft by `/law:rules`; one line per surface in item 2.

```markdown
---
paths:
  - "<surface dir>/<ui glob>"
  - "<token home>"
---

# Every UI style value comes from a token

Binds every agent editing UI in <surfaces>; tests, the token homes themselves, <exemptions from step 2> and geometry computed at runtime (chart coordinates, measured layout) are exempt.

1. Load the `ui-design-runbook` skill before the first edit; its references list every token.
2. Read every style value (colour, spacing, size, radius, shadow, overlay wash, font size and weight, line height, motion duration and easing) from its surface's token home, never as a hex, `rgb()`, px or literal-holding arbitrary value (`rounded-[3px]`; `[var(--token)]` is a token read):
   - <surface>: <token home> through <its class mapping>; a JS style prop through <the JS mirror>.
   - Email: a class in the layout's style block (mail clients read no CSS variables, so the literals live there alone).
3. A value with no token: add the token to its home first, then use it through the token.
4. Existing literals: <lint rule> fails each it detects; one it misses moves to a token when an edit changes its line.
```

Item 4 without a lint rule reads: "Existing literals move to a token when an edit changes their line." The lint rule itself is a gate for `/design:codebase`; its failure message and the rule's pointer line follow `/law:rules` § Placing a rule from a design.

## Questions

Every choice the code and the inputs cannot settle goes to the caller, never guessed; each is marked in the draft as `OPEN-<n>` at every spot it decides. Always asked unless the code or an existing ruling settles it:

- the core law: what the product earns trust through, and the finish every surface reaches (the craft bar's level);
- each saturated hue's one meaning, with its carriers from step 4;
- the motion stance, the model transition and the loops it allows;
- the user and the decision each surface serves, for the craft bar's first line;
- a default law the code contradicts by design: the law moves or the code does.

Each question carries what the code shows (files, carriers, counts), the options, a recommendation first, and the `OPEN-<n>` spots it settles.

## Checks

Run on the draft before returning, each printing the three-state line of `/design:codebase` § Protocol (`CHECK <id> PASS|FAIL|ERROR <detail>`):

- `tokens`: every token name a reference cites exists in its home — FAIL lists the missing; ERROR when no token was parsed from a home.
- `globs`: as `/law:rules` § Placing a rule from a design defines it.
- `contrast`: every pair of step 3 meets its floor — FAIL lists pair, theme and ratio; ERROR when no pair was parsed.
- `links`: every relative link in the draft resolves.
- `size`: `SKILL.md` within 500 lines; every reference over 100 lines opens with a contents list.
- `open`: the `OPEN-` marks left in the draft (`grep -rn 'OPEN-'`) — PASS at zero; FAIL with the count, which equals the unanswered questions' spots.

## Output and hand-off

The draft tree goes to `$HOME/.local/state/pfm/designs/{project}/ui-runbook/`, `{project}` the target repository's directory name minus any leading dot: `skills/ui-design-runbook/SKILL.md`, `skills/ui-design-runbook/references/*.md`, `rules/ui-tokens.md`. Nothing in the project is edited. The reply, in order:

1. The draft path.
2. The install list: `skills/ui-design-runbook/` → `<repo>/.claude/skills/ui-design-runbook/`, `rules/ui-tokens.md` → `<repo>/.claude/rules/ui-tokens.md`, its pointer line → the orientation file.
3. The questions, numbered.
4. The measurements: literal counts per surface with the top files, contrast failures, each `UNMEASURED` item.
5. The check lines.

With the answers, settle each `OPEN-<n>` in the draft, rerun § Checks and reply again. Install waits for `open` PASS: in a project installed from this blueprint, installing into `.claude/` is the `pcm` agent's job, handed the draft path and the install list; elsewhere the owner copies the tree.
