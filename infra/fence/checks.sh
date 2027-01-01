#!/usr/bin/env bash
. "${BASH_SOURCE[0]%"${BASH_SOURCE[0]##*/}"}./shared.sh" || return 1
fence_config_values || return 1

# Check catalogue sourced by dev.sh. The serial blocks retain their original rows.

# engine_sync_build: the fence's one way to get the engine-sync binary (infra/fence/engine-sync.sh).
# shellcheck source=engine-sync.sh
. "${BASH_SOURCE[0]%"${BASH_SOURCE[0]##*/}"}./engine-sync.sh"

checks_templates_clone() {
  # Clone ratchet over the shell / JS / Python surface (scripts/clone-check.sh,
  # jscpd against .jscpd-baseline.json): a NEW clone fails, named; its own
  # broken state is `CLONES ERROR` and rc 2, never a PASS.
  run "templates: clone-check self-test" -- bash "$REPO_ROOT/scripts/test-clone-check.sh"
  run "templates: clone ratchet (jscpd)" -- bash "$REPO_ROOT/scripts/clone-check.sh"
}

checks_templates_fence_serial() {
  run "templates: fence script self-tests" -- bash -c 'for t in "$1"/infra/fence/tests/*_test.sh; do echo "== $t"; bash "$t" || exit 1; done' _ "$REPO_ROOT"
}

checks_templates_plugin_logs() {
  run "templates: plugin-logs self-test" -- bash "$REPO_ROOT/scripts/test-plugin-logs.sh"
  run "templates: platform door self-test" -- bash "$REPO_ROOT/scripts/test-platform.sh"
  run "templates: release installer self-test" -- bash "$REPO_ROOT/scripts/test-install.sh"
}

# The plugin lab's hermetic half: its shell linted at warning level
# (infra/plugin-lab/.shellcheckrc), then every self-test it ships side by side —
# each file owns its temp root and private tmux sockets — so the slowest suite, not
# their sum, sets the step's wall.
# The live half spends money and runs on the host: docs/dev/testing/plugin-lab.md.
checks_templates_plugin_lab() {
  local lab="$REPO_ROOT/infra/plugin-lab"
  if ! need_tool shellcheck templates; then
    fail_step "plugin-lab shell NOT LINTED — shellcheck is missing"
  else
    run "templates: plugin-lab shellcheck" -- bash -c 'cd "$1" && shellcheck -x -S warning lab lib/*.sh hooks/*.sh scenarios/*/*.sh tests/*.sh tests/*/*_test.sh tests/fakes/* tests/fixtures/scenarios/*/*.sh' _ "$lab"
  fi
  run "templates: plugin-lab self-tests" -- bash -c 'out=$(mktemp -d) || exit 1; trap "rm -rf \"\$out\"" EXIT; n=0
    for t in "$1"/tests/lib/*_test.sh "$1"/tests/hooks/*_test.sh "$1"/tests/*_test.sh; do
      [[ -f "$t" ]] || { echo "NOT RUN: no suite matches $t"; exit 1; }
      n=$((n + 1)); printf "%s\n" "$t" > "$out/$n.name"; bash "$t" > "$out/$n.log" 2>&1 & echo $! > "$out/$n.pid"
    done
    red=0
    for i in $(seq 1 "$n"); do
      wait "$(cat "$out/$i.pid")"; rc=$?
      echo "== $(cat "$out/$i.name") rc=$rc"; cat "$out/$i.log"
      (( rc == 0 )) || red=$((red + 1))
    done
    echo "plugin-lab self-tests: $n suites, $red red"; (( red == 0 ))' _ "$lab"
}

checks_templates_leak() {
  head_ "templates — leak gate"
  run "templates: leak-check self-test" -- bash "$REPO_ROOT/scripts/test-leak-check.sh"
  # EVERY tracked file in this repo is published, so the gate scans the
  # whole tracked tree — the same set CI scans — plus every changed or
  # untracked non-ignored file, whatever the tree's state. A pathspec here
  # once printed "clean" having scanned none of docs/, .claude/ or infra/,
  # and the count made the claim look earned. Deleted paths are dropped and
  # COUNTED rather than handed to leak-check, whose --files mode correctly
  # refuses to call a list of non-files clean. A submodule (a gitlink, mode
  # 160000) is another repository, scanned by that repository's own gate: it
  # is left out by name and COUNTED, never read as a deleted path. BROKEN
  # STATE: a git listing that could not be read is a red row, never a scan of
  # nothing.
  local tracked stage gitlinks porcelain changed candidate leak_list
  local present=0 changed_n=0 gone=0 submodules=0 leak_out leak_rc
  if ! tracked="$(repo_git ls-files)" || ! stage="$(repo_git ls-files --stage)" ||
    ! porcelain="$(repo_git status --porcelain --untracked-files=all)"; then
    fail_step "leak-check: the tracked or changed file list could not be read from git — nothing was scanned"
  else
    gitlinks=$(awk -F '\t' '$1 ~ /^160000 / { print $2 }' <<<"$stage")
    submodules=$(grep -c . <<<"$gitlinks" || true)
    changed=$(awk '{print $NF}' <<<"$porcelain" | grep -v '/$' || true)
    mkdir -p "$TMP_BASE/templates"
    leak_list="$TMP_BASE/templates/leak-candidates.z"
    : > "$leak_list"
    while IFS= read -r candidate; do
      [[ -z "$candidate" ]] && continue
      if [[ -f "$candidate" ]]; then
        printf '%s\0' "$candidate" >> "$leak_list"; present=$((present + 1))
      else
        gone=$((gone + 1))
      fi
    done < <(printf '%s\n%s\n' "$tracked" "$changed" | sort -u | grep -vxF -f <(printf '%s\n' "$gitlinks"))
    while IFS= read -r candidate; do
      [[ -n "$candidate" && -f "$candidate" ]] && changed_n=$((changed_n + 1))
    done <<<"$changed"
    if (( present == 0 )); then
      fail_step "leak-check: the candidate list holds no file present on disk — the LIST is broken, nothing was scanned"
    else
      # xargs batches the list so no argument list overflows; any red batch
      # makes xargs non-zero, and a non-empty list never yields an empty batch.
      # The output is kept: a scan under the explicit `!structural-only` policy
      # applied no private denylist, prints PRIVATE COVERAGE SKIPPED, and its
      # row must say so instead of reading as the full scan.
      leak_out="$TMP_BASE/templates/leak-out.txt"
      leak_rc=0
      xargs -0 scripts/leak-check.sh --files < "$leak_list" > "$leak_out" 2>&1 || leak_rc=$?
      cat "$leak_out"
      if (( leak_rc != 0 )); then
        fail_step "leak-check FAILED — brand / PII / machine-path string in a public file, or a batch could not be scanned"
      elif grep -q 'PRIVATE COVERAGE SKIPPED' "$leak_out"; then
        ok "leak-check clean (STRUCTURAL-ONLY: the private denylist was NOT applied — ${present} file(s): the whole tracked tree plus ${changed_n} changed, ${gone} deleted path(s) skipped, ${submodules} submodule(s) left to their own repository's gate)"
      else
        ok "leak-check clean (${present} file(s): the whole tracked tree plus ${changed_n} changed, ${gone} deleted path(s) skipped, ${submodules} submodule(s) left to their own repository's gate)"
      fi
    fi
  fi

}

checks_templates_placeholders() {
  head_ "templates — placeholder registry"
  # Scope: markdown templates only. Shell/JS templates use {VAR} for their own
  # runtime values, which are not install placeholders and never will be.
  # PLACEHOLDERS.md registers BOTH classes a markdown template can carry —
  # install placeholders SETUP fills, and the runtime metavariables it must
  # NOT fill (its own § Runtime metavariables). So an unregistered token is
  # genuinely unruled, not merely uncategorised, and FAILS: a warning here
  # was read by nobody and let a token sit unruled release after release.
  local used unregistered out
  used=$(grep -rhoE '\{[A-Z][A-Z0-9_]+\}' --include='*.md' templates 2>/dev/null | sort -u || true)
  if [[ -z "$used" ]]; then
    fail_step "placeholder scan produced NO tokens at all — the SCAN is broken, not the templates"
  else
    unregistered=$(comm -23 <(printf '%s\n' "$used") \
                            <(grep -ohE '\{[A-Z][A-Z0-9_]+\}' docs/PLACEHOLDERS.md | sort -u))
    if [[ -z "$unregistered" ]]; then
      ok "every markdown-template token is registered in PLACEHOLDERS.md ($(wc -l <<<"$used") tokens)"
    else
      if [[ -n "${PFM_DEV_FENCE:-}" ]]; then
        out="$(mktemp)"
      else
        out="$TMP_BASE/templates/unregistered-tokens.txt"
        mkdir -p "$TMP_BASE/templates"
      fi
      printf '%s\n' "$unregistered" > "$out"
      fail_step "$(wc -l <<<"$unregistered") of $(wc -l <<<"$used") markdown-template tokens are absent from PLACEHOLDERS.md — register each as an install placeholder or under § Runtime metavariables"
      # The fence's private /tmp is removed at exit. Keep the complete failure
      # list in the retained log, not only a pointer to that ephemeral file.
      info "unregistered tokens (complete list):"
      while IFS= read -r tok; do info "  $tok"; done < "$out"
      info "most frequent 10:"
      grep -rhoE '\{[A-Z][A-Z0-9_]+\}' --include='*.md' templates \
        | grep -xFf "$out" | sort | uniq -c | sort -rn | head -10 \
        | while read -r n tok; do info "  ${n}x  $tok"; done
    fi
  fi

}

checks_templates_scratch_paths() {
  head_ "templates — scratch-path policy"
  # Scratch artifacts belong in /tmp/<project>/<purpose>, never in a repo-local
  # tmp/. This catches the straggler an edit pass missed, which is the whole
  # point: it enumerates tracked files rather than trusting that the sweep was
  # complete. Its own broken state is distinct — a git listing that cannot be
  # read is a FAIL naming git, never an empty sweep reported clean.
  # NUL-delimited through a file: a command substitution drops NUL bytes, so
  # capturing `ls-files -z` into a variable silently collapses the list into
  # one blob and the scan reports clean because it scanned nothing.
  mkdir -p "$TMP_BASE/templates"
  if ! repo_git ls-files -z > "$TMP_BASE/templates/tracked.z" 2>/dev/null; then
    fail_step "scratch-path policy: the tracked-file list could not be read from git — nothing was scanned"
  else
    # Excluded, and SAID so rather than filtered in silence: shipped release
    # notes, generated mirrors, and the two measurement
    # records that name where a past capture actually landed — rewriting
    # those would misstate history. An exclusion that hides its own work is
    # the next bug, so the count and the list are printed on every run.
    local exclude='^(releases/|CHANGELOG\.md|\.codex/|\.opencode/|AGENTS\.md|docs/dev/testing/timing\.md$|pfm/\.testtiming\.yml$)'
    # grep needs /dev/null as a second operand: BSD xargs runs the utility
    # even on empty input, and a bare `grep PATTERN` then reads stdin and
    # hangs the gate forever instead of reporting an empty sweep.
    all_hits=$(xargs -0 grep -lE '(^|[^/[:alnum:]_.-])tmp/(timing|flights|lanes|professor_)' /dev/null \
      < "$TMP_BASE/templates/tracked.z" 2>/dev/null || true)
    strays=$(printf '%s\n' "$all_hits" | grep -vE "$exclude" | grep -v '^$' || true)
    excluded=$(printf '%s\n' "$all_hits" | grep -cE "$exclude" || true)
    info "scratch-path scan: $excluded historical-record path(s) excluded by name (release notes, mirrors, measurement records)"
    if [[ -z "$strays" ]]; then
      ok "no tracked file names a migrated scratch purpose under a repo-local tmp/"
    else
      fail_step "$(wc -l <<<"$strays" | tr -d ' ') tracked file(s) still name a repo-local tmp/ path — repoint them at /tmp/<project>/<purpose>"
      while read -r f; do [[ -n "$f" ]] && info "  $f"; done <<< "$strays"
    fi

    # The sweep above only knows the purposes one migration moved. The policy
    # itself is checked on CODE (prose that merely mentions a path is not a
    # write): (A) a repo-rooted tmp/ — `$ROOT/tmp/`, `path.join(repoRoot, 'tmp')`,
    # Go's cwd-relative `filepath.Join("tmp", …)`; (B) a fixed-name bare
    # `/tmp/<name>` a host run shares with every other checkout. Allowed: the
    # derived `/tmp/$PROJECT/…` forms, anonymous `mktemp` templates (XXXXXX),
    # tmux's own `/tmp/tmux-<uid>` socket dir, and the plugin check's
    # `/tmp/plugin-<x>`, made only in the fence, where each run has a /tmp of its
    # own (scripts/check/plugin.sh). Container-only code (the
    # fence, the e2e docker run) and test fixtures are excluded
    # BY NAME and counted, never filtered in silence; zero code files scanned
    # is a broken scan, not a clean tree. A comment line names a path, it does
    # not write one, so hits whose text opens with #, // or * are dropped; nor
    # does a shell existence test (`[ -d "$ROOT/tmp/x" ]`), so a repo-rooted
    # hit inside one is dropped too.
    local code_ext='\.(sh|bash|mjs|js|ts|py|go)$'
    local code_skip='^(infra/fence/|scripts/e2e-linux\.sh$)|(_test\.go|\.test\.(mjs|js|ts))$|/testdata/'
    local code_z="$TMP_BASE/templates/tracked-code.z" code_n code_skipped repo_local bare
    grep -zE "$code_ext" < "$TMP_BASE/templates/tracked.z" | grep -zvE "$code_skip" > "$code_z" || true
    code_n=$(tr -cd '\0' < "$code_z" | wc -c | tr -d ' ')
    code_skipped=$(grep -zE "$code_ext" < "$TMP_BASE/templates/tracked.z" | grep -zcE "$code_skip" || true)
    if [[ "$code_n" -eq 0 ]]; then
      fail_step "scratch-path policy: NO tracked code file was scanned — the SCAN is broken, not the tree"
    else
      repo_local=$(xargs -0 grep -nE '(\$\{?(ROOT|REPO_ROOT|repo_root|repoRoot|WORKTREE)\}?|\{repo-root\})/tmp/|path\.join\([A-Za-z_]+, *['"'"'"]tmp['"'"'"]|filepath\.Join\("tmp"' \
        /dev/null < "$code_z" 2>/dev/null | grep -vE '^[^:]+:[0-9]+:[[:space:]]*(#|//|\*)' \
        | grep -vE '\[ -[def] "?\$\{?[A-Za-z_]+\}?/tmp/[^]]*\]' || true)
      bare=$(xargs -0 grep -nE '(^|[^A-Za-z0-9_}.-])/tmp/[A-Za-z0-9_.-]' /dev/null < "$code_z" 2>/dev/null \
        | grep -vE '^[^:]+:[0-9]+:[[:space:]]*(#|//|\*)' | grep -vE 'XXXXXX|/tmp/(tmux|plugin)-' || true)
      info "scratch-path policy: $code_n code file(s) scanned; $code_skipped excluded by name (container-only fence code, the e2e docker run, test fixtures)"
      if [[ -z "$repo_local$bare" ]]; then
        ok "no tracked code writes a repo-local tmp/ or a fixed-name bare /tmp path"
      else
        fail_step "$(printf '%s\n%s\n' "$repo_local" "$bare" | grep -c . | tr -d ' ') scratch write(s) outside /tmp/<project>/<purpose> — derive the project dir, or use an anonymous mktemp"
        while read -r hit; do info "  $hit"; done < <(printf '%s\n%s\n' "$repo_local" "$bare" | grep .)
      fi
    fi
  fi

}

checks_templates_descriptions() {
  head_ "templates — description registry"
  # A `description:` is the routing registry (/law:prompt). An
  # unquoted `: ` in one breaks the YAML: Claude Code's lenient parser still
  # registers the entry, a stricter runtime silently drops it, and no prompt
  # rule can see it. The script distinguishes its own broken state from a
  # clean tree (exit 2 toolchain, 3 empty scan, 4 git could not list the
  # repository, 1 real failure); any other exit is the script crashing.
  if scripts/description-check.sh; then
    ok "every tracked frontmatter parses; description budget reported above"
  else
    case $? in
      1) fail_step "a tracked frontmatter does not parse as YAML — quote the value or remove the bare ': ' (see the list above)" ;;
      2) fail_step "description-check could not run (python3/PyYAML absent) — NO frontmatter was parsed" ;;
      3) fail_step "description-check scanned nothing — the SCAN is broken, not the tree" ;;
      4) fail_step "description-check could not locate or list the repository through git — NO frontmatter was parsed" ;;
      *) fail_step "description-check crashed (exit $?) — NOT a verdict on the tree" ;;
    esac
  fi

}

checks_engine_sync_policy() { # <home>: stage the shipped machine policy as the home's ~/.claude/engine-sync.json for a compiler's jail
  local policy="$REPO_ROOT/templates/global/engine-sync.json" destination="$1/.claude"
  if ! mkdir -p "$destination" || ! cp "$policy" "$destination/engine-sync.json"; then
    echo "engine-sync: machine policy could not be staged from $policy into $destination/engine-sync.json" >&2
    return 1
  fi
}

checks_mirror_tree() { # the scratch tree every mirror gate reads: the tree under test plus the mirrors built from it
  echo "$TMP_BASE/engine-sync/mirror-tree"
}

checks_mirror_tree_ready() { # the generation step built the mirrors there and said so
  [[ -f "$(checks_mirror_tree).built" ]]
}

checks_repo_git() { # git over the tree under test: the fence hands the mounted tree's git dir in the environment
  if [[ -n "${PFM_DEV_REPO_GIT_DIR:-}" && -n "${PFM_DEV_REPO_WORK_TREE:-}" ]]; then
    git -C "$REPO_ROOT" --git-dir="$PFM_DEV_REPO_GIT_DIR" --work-tree="$PFM_DEV_REPO_WORK_TREE" \
      -c safe.directory="$PFM_DEV_REPO_WORK_TREE" "$@"
  else
    git -C "$REPO_ROOT" "$@"
  fi
}

checks_mirror_tree_stage() { # <dest>: the tree under test as a scratch git repo — every tracked and unignored file, no generated mirror
  local dest="$1" list rc=0
  rm -rf "$dest" && mkdir -p "$dest" || { echo "mirror tree: cannot create $dest" >&2; return 1; }
  list="$(mktemp "$dest.list.XXXXXX")" || { echo "mirror tree: cannot create a file list beside $dest" >&2; return 1; }
  if ! checks_repo_git ls-files -z --cached --others --exclude-standard >"$list"; then
    echo "mirror tree: git could not list the tree under test at $REPO_ROOT" >&2
    rm -f "$list"
    return 1
  fi
  # A submodule is a gitlink the list names as one path: its checkout belongs to
  # its own repository's gate, never the mirrors'. A path tracked but deleted in
  # the tree under test has nothing to copy.
  checks_repo_git ls-files -s -z | tr '\0' '\n' | awk -F'\t' '$1 ~ /^160000 / {print $2}' >"$list.submodules" || rc=$?
  if [[ "$rc" -eq 0 ]]; then
    # grep exits 1 when the list is empty after the filter: a tree of submodules only.
    if grep -zvxFf "$list.submodules" "$list" >"$list.files"; then :; elif [[ $? -ne 1 ]]; then rc=2; fi
  fi
  if [[ "$rc" -eq 0 ]]; then
    # Only the deleted paths drop out here; any other create- or extract-side failure fails the copy.
    while IFS= read -r -d '' path; do
      if [[ -e "$REPO_ROOT/$path" || -L "$REPO_ROOT/$path" ]]; then printf '%s\0' "$path"; fi
    done <"$list.files" >"$list.present" || rc=$?
  fi
  if [[ "$rc" -eq 0 ]]; then
    (set -o pipefail; tar -C "$REPO_ROOT" --null -T "$list.present" -cf - | tar -C "$dest" -xf -) || rc=$?
  fi
  rm -f "$list" "$list.submodules" "$list.files" "$list.present"
  if [[ "$rc" -ne 0 ]]; then
    echo "mirror tree: copying the tree under test into $dest failed (exit $rc)" >&2
    return 1
  fi
  if ! git -C "$dest" init -q || ! git -C "$dest" add -A; then
    echo "mirror tree: git could not index the copy at $dest" >&2
    return 1
  fi
}

checks_templates_mirrors_generate() {
  local es_bin="$TMP_BASE/engine-sync/engine-sync"
  local tree home="$TMP_BASE/engine-sync/mirror-home"
  tree="$(checks_mirror_tree)"
  head_ "templates — generate the engine mirrors"
  # The mirrors (AGENTS.md, .codex/**, .opencode/**) are untracked, so the tree
  # under test holds whatever the last host build left in them, built from the
  # host's own engine-sync and policy: a fresh worktree holds none, and one
  # built before a rename holds the old roster. The gate never reads them.
  # It stages a scratch copy of the tree under test and builds the mirrors
  # there with engine-sync built from its mounted source (never a host
  # binary) under the tree's own machine policy, in an empty home; every
  # mirror gate below reads that copy.
  rm -f "$tree.built"
  if ! need_tool go templates || ! need_tool node templates || ! need_tool git templates || ! need_tool tar templates; then
    fail_step "mirror generation could not run — no mirror gate below is a verdict on the tree"
  elif ! engine_sync_build_once "$es_bin"; then
    fail_step "mirror generation could not run — the engine-sync binary could not be built (see above); no mirror gate below is a verdict on the tree"
  elif ! checks_engine_sync_policy "$home"; then
    fail_step "mirror generation could not run — the machine policy could not be staged (see above); no mirror gate below is a verdict on the tree"
  elif ! mkdir -p "$home" || ! checks_mirror_tree_stage "$tree"; then
    fail_step "mirror generation could not run — the tree under test could not be staged (see above); no mirror gate below is a verdict on the tree"
  else
    local report="$TMP_BASE/engine-sync/mirror-build.log" rc=0
    HOME="$home" "$es_bin" build "$tree" >"$report" 2>&1 || rc=$?
    if [ "$rc" -eq 0 ] && : >"$tree.built"; then
      ok "engine mirrors generated from the tree under test ($(tail -n 1 "$report"))"
    else
      cat "$report"
      fail_step "mirror generation FAILED (engine-sync build exit $rc) — the tree under test does not compile to mirrors (see above); no mirror gate below is a verdict on the tree"
    fi
  fi

}

checks_templates_generated_agents() {
  local es_bin="$TMP_BASE/engine-sync/engine-sync" sources="$REPO_ROOT/templates/global/agents"
  local jail home src names declared name rendered=0 missing="" out rc=0 named="" stale unknown="" unmapped="" path
  local tracked="$REPO_ROOT/templates/generated/agents" kept fixture inventory
  head_ "templates — generated agents render"
  # A machine agent .md file carrying from: is a declaration: engine-sync renders
  # it as a generated agent, the source agent with swapped body text; a shared file
  # below a subdirectory is never an agent. A swap whose text drifted from its
  # source fails only when engine-sync renders it, which an adopter's install
  # does: this step renders every declaration with the real binary, built
  # from the mounted source, into a jail home and Codex home (the real $HOME is
  # never read or written). Its own broken state is a red line: a declaration
  # that cannot be read, no agent at all, a render error, or a
  # rendered count that differs from the declared count (a lookup that found
  # nothing would otherwise read as clean). The jail declares the gpt-agents
  # capability, so the opt-in declarations render too; the render without it is
  # scripts/check-agent-roster.test.mjs's. The policy renders declarations into
  # the clone's templates/generated/agents, which is tracked: the render runs
  # on a copy of templates/, and any difference from the tracked directory (a
  # stale, missing or orphan file) is a red line naming the files. The same run
  # also renders every OpenCode twin: an `unknown MCP server` warning means an
  # agent's tools line names a server the twin cannot grant, so the twin loses
  # the tool, and the warning is a red line naming each server; an `unmapped
  # OpenCode model alias` warning means a twin lost its model pin, and is a red
  # line naming each alias. Only files git tracks or would track are judged: a
  # developer's gitignored local-only agent never ships, so the copy drops every
  # ignored path before the inventory, the render and the stale comparison read
  # it, and a git that cannot list them is a red line, never a guess.
  if ! need_tool go templates || ! need_tool python3 templates || ! need_tool git templates; then
    fail_step "generated agents NOT RENDERED — the toolchain is missing"
    return
  elif ! engine_sync_build_once "$es_bin"; then
    fail_step "generated agents NOT RENDERED — the engine-sync binary could not be built (see above)"
    return
  elif [[ ! -d "$sources" ]]; then
    fail_step "generated agents NOT RENDERED — $sources is missing, so nothing was looked up"
    return
  fi
  mkdir -p "$TMP_BASE/engine-sync"
  if ! jail="$(mktemp -d "$TMP_BASE/engine-sync/generated-agents.XXXXXX")"; then
    fail_step "generated agents NOT RENDERED — the jail home could not be created under $TMP_BASE/engine-sync"
    return
  fi
  home="$jail/home"
  src="$jail/src"
  kept="$jail/tracked-generated"
  mkdir -p "$home/.claude" "$home/.codex" "$src"
  if ! cp -a "$REPO_ROOT/templates" "$src/templates"; then
    fail_step "generated agents NOT RENDERED — templates/ could not be copied into the jail"
    rm -rf "$jail"
    return
  fi
  if ! checks_repo_git ls-files -z --others --ignored --exclude-standard -- templates >"$jail/ignored.z"; then
    fail_step "generated agents NOT RENDERED — git could not list the ignored files under templates/ at $REPO_ROOT, so local-only files cannot be told from the tree under test"
    rm -rf "$jail"
    return
  fi
  while IFS= read -r -d '' path; do
    rm -f -- "$src/$path" || { rc=1; break; }
  done <"$jail/ignored.z"
  # The tracked render moves aside so an orphan or a stale file shows against a fresh one.
  if (( rc != 0 )) || { [[ -e "$src/templates/generated" ]] && ! mv "$src/templates/generated" "$kept"; }; then
    fail_step "generated agents NOT RENDERED — the ignored files could not be dropped from the jail copy of templates/"
    rm -rf "$jail"
    return
  fi
  if names="$(python3 -I "$REPO_ROOT/scripts/agent-source-inventory.py" "$src/templates/global/agents" --declarations 2>&1)"; then
    : # The parsed inventory is counted below.
  else
    rc=$?
    names="${names//"$src"/"$REPO_ROOT"}" # an error names the repository path, never the removed jail
    # Only the producer's exit 1 REJECTED is a source parse failure.
    if [[ "$rc" -eq 3 && "$names" == "GAP install"* ]]; then
      fail_step "generated agents NOT RENDERED — $names"
    elif [[ "$rc" -eq 1 && "$names" == "agent-source-inventory: REJECTED"* ]]; then
      fail_step "generated agents NOT RENDERED — agent sources do not parse: $names"
    else
      fail_step "generated agents NOT RENDERED — agent source lookup failed (exit $rc): $names"
    fi
    rm -rf "$jail"
    return
  fi
  # pfm's unit tests read the agent inventory from a tracked fixture (testjail's registry.go) and
  # start no interpreter: the fixture equals the inventory of the tree under test, or is stale.
  fixture="$REPO_ROOT/pfm/internal/testjail/testdata/global-agents.json"
  if ! inventory="$(cd "$src" && python3 -I "$REPO_ROOT/scripts/agent-source-inventory.py" templates/global/agents 2>&1)"; then
    fail_step "agent inventory fixture NOT CHECKED — the inventory failed: $inventory"
  elif [[ "$inventory" != "$(cat "$fixture" 2>&1)" ]]; then
    fail_step "agent inventory fixture is stale: python3 -I scripts/agent-source-inventory.py templates/global/agents > pfm/internal/testjail/testdata/global-agents.json"
  fi
  declared=$(grep -c . <<<"$names" || true)
  # Sources without a declaration still render their Codex and OpenCode twins, whose warnings are judged below.
  if [[ "$inventory" == "[]" ]]; then
    fail_step "generated agents NOT RENDERED — agent sources hold no agent, so nothing could render"
    rm -rf "$jail"
    return
  fi
  out="$jail/engine-sync-global.out"
  if ! checks_engine_sync_policy "$home"; then
    fail_step "generated agents NOT RENDERED — the machine policy could not be staged in the jail"
    rm -rf "$jail"
    return
  fi
  env -u XDG_CONFIG_HOME -u XDG_DATA_HOME -u XDG_STATE_HOME -u ENGINE_SYNC_HOME -u ENGINE_SYNC_STATE -u CODEX_HOME \
    HOME="$home" "$es_bin" global --home "$home" --source-repo "$src" \
    --claude-config-dir "$home/.claude" --codex-home "$home/.codex" --capability gpt-agents >"$out" 2>&1 || rc=$?
  if (( rc == 0 )) && grep -Eq 'SECTION-DRIFT|SECTION-MISSING|RENAME-UNUSED|UNSET-MISSING' "$out"; then
    rc=1 # a section override whose original moved on is a named drift, never a clean render
  fi
  if (( rc == 0 )); then
    unknown="$(grep -E 'unknown MCP server' "$out" | sort | uniq -c || true)"
    unmapped="$(grep -E 'unmapped OpenCode model alias' "$out" | sort | uniq -c || true)"
  fi
  if (( rc != 0 )); then
    cat "$out"
    while IFS= read -r name; do
      [[ -n "$name" ]] || continue
      if grep -qE "variant \"$name\"|(SECTION-DRIFT|SECTION-MISSING|RENAME-UNUSED|UNSET-MISSING) $name:" "$out"; then named="${named:+$named, }$name"; fi
    done <<<"$names"
    fail_step "generated agents FAILED to render (engine-sync global exit $rc; declaration named in the error: ${named:-none — read the output above})"
  else
    while IFS= read -r name; do
      [[ -n "$name" ]] || continue # no declaration at all
      # A declaration whose rendered engines block turns Codex off (`codex: false`) has no Codex role by design.
      if [[ -L "$home/.claude/agents/$name.md" && -s "$home/.claude/agents/$name.md" ]] &&
        { [[ -f "$home/.codex/agents/$name.toml" ]] || grep -Eq '^  codex: false$' "$home/.claude/agents/$name.md"; }; then
        rendered=$((rendered + 1))
      else
        missing="${missing:+$missing, }$name"
      fi
    done <<<"$names"
    # A policy without a source-repository generated directory renders into
    # the home store: neither side exists and there is nothing to compare.
    stale=""
    if [[ -e "$src/templates/generated/agents" || -e "$kept/agents" ]]; then
      mkdir -p "$src/templates/generated/agents" # a render of nothing is an empty directory: each tracked file is named
      stale="$(diff -rq "$src/templates/generated/agents" "$kept/agents" 2>&1 || true)"
      stale="${stale//"$kept/agents"/"$tracked"}" # the filtered copy stands for the tracked directory, named by its repository path
    fi
    if (( rendered != declared )); then
      cat "$out"
      fail_step "generated agents: $rendered of $declared declaration(s) rendered — missing: $missing"
    elif [[ -n "$unknown" ]]; then
      printf '%s\n' "$unknown"
      fail_step "generated agents: engine-sync dropped MCP tools from OpenCode twins ($(grep -c 'unknown MCP server' <<<"$unknown") distinct 'unknown MCP server' warning(s), above) — list the server in templates/global/engine-sync.json, mcp.globalServers, or mcp.claudeOnly when only Claude Code has it, or fix the engine-sync machine path that ignores it"
    elif [[ -n "$unmapped" ]]; then
      printf '%s\n' "$unmapped"
      fail_step "generated agents: engine-sync omitted the model of an OpenCode twin ($(grep -c 'unmapped OpenCode model alias' <<<"$unmapped") distinct 'unmapped OpenCode model alias' warning(s), above) — add the alias to templates/global/engine-sync.json opencode.modelMap, or give the agent an engines.opencode.model alias it maps"
    elif [[ -n "$stale" ]]; then
      printf '%s\n' "$stale"
      fail_step "generated agents: tracked templates/generated/agents differs from a fresh render — run pfm install and commit templates/generated/agents"
    elif (( declared == 0 )); then
      ok "the agent sources carry no declaration; every engine's agents render through engine-sync into a jail home"
    else
      ok "all $declared generated agent(s) render through engine-sync into a jail home ($(paste -sd, - <<<"$names" | sed 's/,/, /g'))"
    fi
  fi
  rm -rf "$jail"

}

# checks_harness_prompts_composer_build <out>: the fleet-prompt composer, built from the tree under test.
checks_harness_prompts_composer_build() {
  GOTOOLCHAIN=local go -C "$REPO_ROOT/pfm" build -o "$1" ./cmd/harness-prompts-compose
}

# checks_harness_prompts_names <dir>: the entry names directly under <dir>, dot files included, sorted.
checks_harness_prompts_names() {
  [[ -d "$1" ]] || return 0
  find "$1" -mindepth 1 -maxdepth 1 -printf '%f\n' | LC_ALL=C sort
}

checks_templates_harness_prompts() {
  local tracked="$REPO_ROOT/pfm/harness-prompts/generated" jail fresh rc=0 composed name
  local stale="" missing="" orphan="" names=""
  head_ "templates — fleet prompts composed"
  # Each engine's fleet prompt is composed at install from the parts under
  # pfm/harness-prompts and tracked under pfm/harness-prompts/generated, so a
  # reader sees the prompt an engine reads. This step builds the composer from
  # the tree under test (pfm/cmd/harness-prompts-compose, which calls the
  # installer's own door for every registered engine), composes into scratch
  # and compares: a tracked file that differs (stale), one never tracked
  # (missing) and one no engine composes (orphan) are one red line naming each.
  # Its own broken state is a red line of its own: no go toolchain, a composer
  # that does not build or fails, or one that composed no engine at all.
  if ! need_tool go templates; then
    fail_step "fleet prompts NOT COMPOSED — the go toolchain is missing"
    return
  fi
  if ! mkdir -p "$TMP_BASE/harness-prompts" || ! jail="$(mktemp -d "$TMP_BASE/harness-prompts/compose.XXXXXX")"; then
    fail_step "fleet prompts NOT COMPOSED — no scratch directory could be created under $TMP_BASE/harness-prompts"
    return
  fi
  if ! checks_harness_prompts_composer_build "$jail/compose"; then
    fail_step "fleet prompts NOT COMPOSED — the composer could not be built from pfm/cmd/harness-prompts-compose (see above)"
    rm -rf "$jail"
    return
  fi
  "$jail/compose" "$REPO_ROOT" "$jail/out" >"$jail/compose.out" 2>&1 || rc=$?
  if (( rc != 0 )); then
    cat "$jail/compose.out"
    fail_step "fleet prompts NOT COMPOSED — the composer failed (exit $rc, see above)"
    rm -rf "$jail"
    return
  fi
  composed=$(grep -c '^composed ' "$jail/compose.out" || true)
  if (( composed == 0 )); then
    cat "$jail/compose.out"
    fail_step "fleet prompts NOT COMPOSED — the composer composed no engine's prompt, so nothing was compared"
    rm -rf "$jail"
    return
  fi
  fresh="$jail/out/pfm/harness-prompts/generated"
  while IFS= read -r name; do
    names="${names:+$names, }$name"
    if [[ ! -e "$tracked/$name" ]]; then
      missing="${missing:+$missing, }$name"
    elif ! cmp -s "$tracked/$name" "$fresh/$name"; then
      stale="${stale:+$stale, }$name"
      diff -u --label "pfm/harness-prompts/generated/$name" --label "fresh composition" "$tracked/$name" "$fresh/$name" | head -n 40
    fi
  done < <(checks_harness_prompts_names "$fresh")
  while IFS= read -r name; do
    [[ -e "$fresh/$name" ]] || orphan="${orphan:+$orphan, }$name"
  done < <(checks_harness_prompts_names "$tracked")
  if [[ -n "$stale$missing$orphan" ]]; then
    local found=""
    [[ -z "$stale" ]] || found="stale: $stale"
    [[ -z "$missing" ]] || found="${found:+$found; }missing: $missing"
    [[ -z "$orphan" ]] || found="${found:+$found; }orphan: $orphan"
    fail_step "fleet prompts: pfm/harness-prompts/generated differs from a fresh composition ($found) — recompose from the checkout root (go -C pfm run ./cmd/harness-prompts-compose \"\$PWD\" \"\$PWD\"), then commit pfm/harness-prompts/generated"
  else
    ok "fleet prompts: all $composed tracked file(s) under pfm/harness-prompts/generated equal a fresh composition ($names)"
  fi
  rm -rf "$jail"
}

checks_templates_mirrors_marker() {
  head_ "templates — codex generated-marker claim"
  # engine-sync never touches a file it does not recognize as generated, so a
  # marked file whose source is gone is a fossil no build can heal: the gate
  # reconciles every marked file's declared source, and every tracked symlink's
  # target, against disk, and fails a fossil BY NAME.
  # The row carries the script's own count line: `0 marked file(s)` reads as the
  # vacuous run it is, instead of the claim that every marked file was examined.
  # It reads the scratch tree the generation step built, never the tree under
  # test's own mirrors.
  local marker_out marker_rc=0
  if ! checks_mirror_tree_ready; then
    fail_step "codex marker claim NOT CHECKED — the mirrors were not generated from the tree under test (see the generation step above)"
  else
    marker_out="$(cd "$(checks_mirror_tree)" && env -u PFM_DEV_REPO_GIT_DIR -u PFM_DEV_REPO_WORK_TREE node scripts/check-codex-markers.mjs 2>&1)" || marker_rc=$?
    printf '%s\n' "$marker_out"
    if [ "$marker_rc" -eq 0 ]; then
      ok "every marked file has a live source; every tracked symlink a tracked target — $(tail -n 1 <<<"$marker_out")"
    else
      fail_step "codex marker claim FAILED — a stranded marker or an orphaned generated file (see output)"
    fi
  fi
  node_test_suite "generated marker claims" "$TMP_BASE/templates/codex-markers.tap" scripts/check-codex-markers.test.mjs

}

checks_templates_mirrors_roster() {
  local es_bin="$TMP_BASE/engine-sync/engine-sync" mirror_home="$TMP_BASE/engine-sync/mirror-home" rc
  head_ "templates — generated agent rosters"
  if ! checks_mirror_tree_ready; then
    fail_step "agent roster NOT GENERATED — the mirrors were not generated from the tree under test, so no roster was compared (see the generation step above)"
  elif ! checks_engine_sync_policy "$mirror_home"; then
    fail_step "agent roster ERROR — the machine policy could not be staged (see above)"
  elif (cd "$(checks_mirror_tree)" && ENGINE_SYNC_BIN="$es_bin" HOME="$mirror_home" node scripts/check-agent-roster.mjs); then
    ok "Codex and OpenCode agent rosters match their Claude sources"
  else
    rc=$?
    if [ "$rc" -eq 2 ]; then
      fail_step "agent roster ERROR — effective configuration could not be read or the check crashed (see the error above)"
    elif [ "$rc" -eq 3 ]; then
      fail_step "agent roster NOT GENERATED — the engine mirrors are absent, so no roster was compared (see above)"
    elif [ "$rc" -eq 4 ]; then
      fail_step "agent roster GAP install — the inventory toolchain is missing, so sources were not scanned (see above)"
    elif [ "$rc" -eq 5 ]; then
      fail_step "agent roster SOURCE REJECTED — the inventory found an invalid agent source (see above)"
    else
      fail_step "agent roster FAILED — a source role is missing or cannot perform its protocol"
    fi
  fi
  # Each roster test blocks on the checker it starts: eight processes share the suite.
  ENGINE_SYNC_BIN="$es_bin" NODE_TEST_SHARDS=8 node_test_suite "generated agent rosters" "$TMP_BASE/templates/agent-roster.tap" scripts/check-agent-roster.test.mjs
}

checks_templates_release_check() {
  head_ "templates — release-check tests and the notes grammar"
  node_test_suite "release-check" "$TMP_BASE/templates/release-check.tap" scripts/release-check.test.mjs
  if node scripts/release-check.mjs notes --all releases >"$TMP_BASE/templates/release-notes.txt" 2>&1; then
    ok "release notes from v0.78.0 on follow docs/RELEASE.md § Release notes ($(grep -m1 '^CHECKED' "$TMP_BASE/templates/release-notes.txt" || echo 'CHECKED line MISSING'))"
  else
    cat "$TMP_BASE/templates/release-notes.txt"
    fail_step "release notes grammar FAILED — a note breaks docs/RELEASE.md § Release notes, or release-check could not run (exit 2 is an ERROR, see output)"
  fi

}

checks_templates_refresh_scope() {
  head_ "templates — refresh-scope fixtures"
  run "templates: refresh-scope fixtures" -- python3 "$REPO_ROOT/scripts/test-refresh-scope.py"

}

checks_templates_prompt_conflicts() {
  head_ "templates — daily prompt conflict check fixtures"
  run "templates: daily prompt conflict check fixtures" -- python3 "$REPO_ROOT/scripts/test-prompt-conflicts.py"
}

checks_templates_plugin_workflows() {
  head_ "templates — plugin workflow shape check fixtures"
  run "templates: plugin workflow shape check fixtures" -- python3 "$REPO_ROOT/scripts/test-check-plugin-workflows.py"
}

checks_templates_plugin_prompts() {
  head_ "templates — plugin prompt check fixtures"
  run "templates: plugin prompt check fixtures" -- python3 "$REPO_ROOT/scripts/test-check-plugin-prompts.py"
}

checks_templates_plugin_install() {
  head_ "templates — plugin install check fixtures"
  run "templates: plugin install check fixtures" -- python3 "$REPO_ROOT/scripts/test-check-plugin-install.py"
}

checks_templates_worktree_script() {
  head_ "templates — machine-global worktree.sh safety"
  if bash "$REPO_ROOT/scripts/test-worktree.sh"; then
    ok "worktree.sh refuses a faulty settings file and a red check, refuses dirty removal, keeps registered paths with spaces, names failed provisioning, and lands only a fast-forward"
  else
    fail_step "worktree.sh regression FAILED — the settings rules, the check, dirty removal, prune registration, provisioning failure handling, land or the header/case verb agreement broke (see output)"
  fi
  if bash "$REPO_ROOT/scripts/test-alloc-ports.sh"; then
    ok "alloc-ports.sh allocates past lsof's network-mount warning, skips a listened port and stops on a real lsof failure"
  else
    fail_step "alloc-ports.sh regression FAILED — host occupancy through lsof broke (see output)"
  fi
  if bash "$REPO_ROOT/scripts/test-worktree-local.sh"; then
    ok "worktree.sh under this repo's settings populates plugins, lands only a fast-forward of develop, and keeps plugin work on remove"
  else
    fail_step "worktree.sh regression under this repo's settings FAILED — plugin init fallback, land, commit or the plugin proof before --force broke (see output)"
  fi
  if bash "$REPO_ROOT/scripts/test-housekeeping.sh"; then
    ok "housekeeping.sh judges each kind of leftover, removes only proven or named work, never work in use, and its printed lines bring it back"
  else
    fail_step "housekeeping.sh regression FAILED — a verdict, a refusal, a removal or a recovery line broke (see output)"
  fi
}

checks_templates_dev_report() {
  head_ "templates — go test report under pipefail"
  if bash "$REPO_ROOT/scripts/test-dev-report.sh" "$REPO_ROOT/.claude/scripts/dev.sh"; then
    ok "go_test_report reaches its log line on filtered and over-cap failure output"
  else
    fail_step "go_test_report regression FAILED — a failing stream aborted the report before its verdict (see output)"
  fi

}

checks_templates_format_md() {
  head_ "templates — format-md hook hands rumdl's unfixed issues to the agent"
  if bash "$REPO_ROOT/scripts/test-format-md-readiness.sh" && bash "$REPO_ROOT/scripts/test-format-md.sh" "$REPO_ROOT/templates/project/scripts/format-md.sh" && bash "$REPO_ROOT/scripts/test-format-md.sh" "$REPO_ROOT/.claude/scripts/format-md.sh"; then
    ok "format-md exits 2 with one UNFIXED line per issue rumdl cannot fix, 0 on a clean file"
  else
    fail_step "format-md regression FAILED — an unfixed rumdl issue must reach the agent as exit 2 with UNFIXED lines (see output)"
  fi

}

checks_templates_unit_script() { # <name>: scripts/test-<name>.sh, the self-test of .claude/scripts/<name>.sh, on its default script
  head_ "templates — test-$1.sh self-test"
  run "templates: test-$1.sh self-test" -- bash "$REPO_ROOT/scripts/test-$1.sh"
}

checks_templates_mirrors_opencode() {
  local es_bin="$TMP_BASE/engine-sync/engine-sync" opencode_home="$TMP_BASE/engine-sync/opencode-verify-home"
  head_ "templates — native opencode mirror"
  # engine-sync built from its mounted source checks and doctors the mirror
  # under a scratch home; verification never depends on or installs a host binary.
  if ! need_tool go templates || ! engine_sync_build_once "$es_bin"; then
    fail_step "opencode mirror NOT CHECKED — the engine-sync binary could not be built (see above)"
  elif ! checks_engine_sync_policy "$opencode_home"; then
    fail_step "opencode mirror NOT CHECKED — the machine policy could not be staged (see above)"
  elif ! checks_mirror_tree_ready; then
    fail_step "opencode mirror NOT CHECKED — the mirrors were not generated from the tree under test (see the generation step above)"
  elif "$es_bin" opencode check "$(checks_mirror_tree)" --home "$opencode_home" \
    && "$es_bin" opencode doctor "$(checks_mirror_tree)" --home "$opencode_home"; then
    ok "opencode mirror parseable and current against the tree under test"
  else
    fail_step "opencode mirror FAILED — the mirror generated from the tree under test does not check (see above)"
  fi

}

checks_templates_theme_glyphs() {
  head_ "templates — theme tab glyph tests"
  node_test_suite "theme tab glyphs" "$TMP_BASE/templates/theme-glyphs.tap" scripts/theme-glyphs.test.mjs
}

# The shell tests' clock check (scripts/shtest-clock-check.sh, no list of exceptions): no shell test sleeps,
# times out or measures the real clock outside the one wait door, scripts/shtest-wait.sh. The door's and the
# check's own self-tests run first; the check's broken state is `ERROR shtest-clock` and rc 2, never a PASS.
checks_templates_shtest_clock() {
  head_ "templates — shell-test clock check"
  run "templates: shell wait door self-test" -- bash "$REPO_ROOT/scripts/test-shtest-wait.sh"
  run "templates: shell-test clock check self-test" -- bash "$REPO_ROOT/scripts/test-shtest-clock-check.sh"
  run "templates: shell-test clock check" -- bash "$REPO_ROOT/scripts/shtest-clock-check.sh"
}

checks_templates_engine_sync_action_tests() {
  head_ "templates — CI engine-sync action tests"
  node_test_suite "engine-sync action" "$TMP_BASE/templates/engine-sync-action.tap" scripts/engine-sync-action.test.mjs

}

checks_templates_install_ping_tests() {
  head_ "templates — install-ping Worker tests"
  node_test_suite "install-ping Worker" "$TMP_BASE/templates/install-ping.tap" \
    infra/install-ping/src/ping.test.mjs infra/install-ping/src/index.test.mjs infra/install-ping/src/stats.test.mjs
  if bash "$REPO_ROOT/infra/install-ping/stats_test.sh"; then
    ok "install-ping stats.sh runs each stats.sql query in order and refuses a non-SELECT"
  else
    fail_step "install-ping stats.sh regression FAILED — its query split, order or non-SELECT refusal broke (see output)"
  fi
}

# skill_unittest_sharded <out> <test file…>: the files' test ids split round-robin over
# SKILL_TEST_SHARDS parallel unittest processes (default: the cores, at most 8), so a skill suite's
# serial CPU time no longer sets the step's wall. <out> holds each `SHARD {i}` block, then one
# aggregate `Ran {n} tests` and `OK`, `OK (skipped={k})` or `FAILED (shards={red}/{all})`; the exit
# is non-zero when a shard fails, a file cannot load, or no test exists.
skill_unittest_sharded() {
  local out="$1"
  shift
  python3 - "$@" >"$out" 2>&1 <<'PY'
import os, re, subprocess, sys, unittest

loader, ids = unittest.TestLoader(), []
def walk(suite):
    for test in suite:
        walk(test) if isinstance(test, unittest.TestSuite) else ids.append(test.id())
for path in sys.argv[1:]:
    name = os.path.splitext(os.path.normpath(path))[0].replace(os.sep, ".")
    try:
        walk(loader.loadTestsFromName(name))
    except Exception as exc:
        print(f"LOAD FAILED {path}: {exc!r}")
        print("Ran 0 tests\nFAILED (load)")
        sys.exit(1)
    if loader.errors:
        print(f"LOAD FAILED {path}:\n" + "\n".join(loader.errors))
        print("Ran 0 tests\nFAILED (load)")
        sys.exit(1)
if not ids:
    print("Ran 0 tests")
    sys.exit(1)
want = os.environ.get("SKILL_TEST_SHARDS") or str(min(int(os.environ["PFM_FENCE_SKILL_SHARD_MAX"]), os.cpu_count() or 1))
count = max(1, min(int(want), len(ids)))
shards = [ids[i::count] for i in range(count)]
procs = [subprocess.Popen([sys.executable, "-m", "unittest", *chunk], stdout=subprocess.PIPE,
                          stderr=subprocess.STDOUT, text=True) for chunk in shards]
ran = skipped = red = 0
for i, proc in enumerate(procs, 1):
    text = proc.communicate()[0]
    print(f"SHARD {i}/{count} rc={proc.returncode} tests={len(shards[i - 1])}\n{text}")
    got = re.search(r"^Ran (\d+) tests?", text, re.M)
    ran += int(got.group(1)) if got else 0
    skipped += sum(int(n) for n in re.findall(r"skipped=(\d+)", text))
    red += proc.returncode != 0 or not got
print(f"Ran {ran} tests")
print(f"FAILED (shards={red}/{count})" if red else f"OK (skipped={skipped})" if skipped else "OK")
sys.exit(1 if red else 0)
PY
}

# checks_python_suite <label> <directory>: the *_test.py files of one directory; red when one fails, is skipped or none ran.
checks_python_suite() {
  local label="$1" directory="$2" out="$TMP_BASE/templates/${1// /-}.txt"
  head_ "templates — $label tests"
  mkdir -p "$TMP_BASE/templates"
  if ! compgen -G "$directory/*_test.py" >/dev/null; then
    fail_step "$label tests NOT RUN — $directory/ holds no *_test.py"
  elif ! skill_unittest_sharded "$out" "$directory/"*_test.py; then
    cat "$out"
    if grep -Eq '^Ran 0 tests?' "$out"; then
      fail_step "$label tests NOT RUN — unittest ran zero tests; a green exit with no test is not a pass"
    else
      fail_step "$label tests FAILED — a behaviour regressed, or python3 could not run the suite (see output)"
    fi
  elif ! grep -Eq '^Ran [1-9][0-9]* tests?' "$out"; then
    cat "$out"
    fail_step "$label tests NOT RUN — unittest ran zero tests; a green exit with no test is not a pass"
  elif grep -Eq 'skipped=[1-9]' "$out"; then
    cat "$out"
    fail_step "$label tests SKIPPED — a skipped test is a named gap, never a pass"
  else
    ok "$label tests hold ($(grep -Eo '^Ran [0-9]+ tests?' "$out" | tail -1))"
  fi
}

checks_templates_skill_tests() {
  local skill
  for skill in codeprobe chatlog interaction-faults; do
    checks_python_suite "$skill skill" "templates/global/skills/$skill"
  done
}

checks_templates_pfm_python_tests() {
  checks_python_suite "pfm python library" pfm/python
}

checks_templates_output_styles() {
  head_ "templates — output styles retired"
  # Output styles are retired, and their absence is ASSERTED rather than assumed:
  # every Claude launch pins `--settings {"outputStyle":"default"}`, so a style
  # file that reappeared would be INERT rather than wrong. Nothing would fail, no
  # persona would change, and the only symptom would be a file everyone believes
  # is doing something. A gate that looks is the only way that surfaces.
  # Its own broken state: a git listing or a settings file it cannot read is a
  # FAIL naming it, never a clean sweep.
  local tracked settings rc found=0
  if ! tracked="$(repo_git ls-files -- .claude/output-styles)"; then
    fail_step "output styles NOT CHECKED — the tracked-file list could not be read from git"
    return
  fi
  if [[ -n "$tracked" ]]; then
    fail_step "tracked .claude/output-styles/ exists — output styles are retired and every launch pins outputStyle=default, so anything there is inert"
    found=1
  fi
  if [[ -d .claude/output-styles ]]; then
    fail_step ".claude/output-styles exists on disk — output styles are retired; remove it"
    found=1
  fi
  for settings in .claude/settings.json templates/project/settings.json templates/project/settings-global.json; do
    [[ -f "$settings" ]] || continue
    rc=0
    jq -e 'has("outputStyle")' "$settings" >/dev/null 2>&1 || rc=$?
    case "$rc" in
      0) fail_step "$settings sets outputStyle — output styles are retired and every launch pins default"; found=1 ;;
      1) ;;
      *) fail_step "$settings could not be read as a JSON object (jq exit $rc) — its outputStyle NOT CHECKED"; found=1 ;;
    esac
  done
  [[ "$found" == 1 ]] || ok "no output style is tracked, on disk, or set in a settings file"
}

# One catalogue for the serial runner and the parallel gate. The serial fence
# self-test aggregate stays at its boundary: the gate registers each suite.
checks_named_template_steps() { # <callback> <name>...: register the matching checks_templates_<name> command
  local add="$1" name
  shift
  for name in "$@"; do
    "$add" "templates.$name" "checks_templates_${name//-/_}" || return 1
  done
}

checks_templates_steps() { # <callback>: callback <step name> <command> [args...]
  local add="$1" name
  checks_named_template_steps "$add" mirrors clone leak plugin-logs plugin-lab placeholders scratch-paths descriptions \
    generated-agents harness-prompts release-check refresh-scope prompt-conflicts plugin-workflows plugin-prompts plugin-install worktree-script dev-report \
    format-md theme-glyphs shtest-clock || return 1
  for name in test gate unit-path; do
    "$add" "templates.$name-tests" checks_templates_unit_script "$name" || return 1
  done
  checks_named_template_steps "$add" engine-sync-action-tests install-ping-tests skill-tests pfm-python-tests
}

checks_templates_step_serial() { shift; "$@"; }

checks_templates() {
  checks_templates_fence_serial
  checks_templates_steps checks_templates_step_serial
}

checks_pfm_verify() {
  local d="$1"
  # Vet both test tiers: the unit tier untagged (a unit test calling a jail-only helper fails here),
  # the jail tier under -tags jail (the *_jail_test.go files and their helpers).
  run "pfm: go vet" -- bash -c 'go -C "$1" vet ./... && go -C "$1" vet -tags jail ./... && go -C "$1" vet -tags journey ./journey/...' _ "$d"
  # The release binaries ship for macOS: vet the darwin build tags too, so a
  # darwin-only file is judged here and not first by CI.
  run "pfm: go vet (darwin/arm64)" -- env GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 \
    bash -c 'go -C "$1" vet ./... && go -C "$1" vet -tags jail ./... && go -C "$1" vet -tags journey ./journey/...' _ "$d"
  # Formatting and lint through the pinned golangci-lint (infra/fence/tools.env):
  # the Makefile names TOOLCHAIN-MISSING when the tool is absent — `make
  # tools` on the host; the fence image bakes it in. lint-new judges only
  # lines changed since origin/main, the base CI uses; `make lint` is the full backlog.
  run "pfm: fmt-check (gofumpt + gci + golines)" -- make -C "$d" --no-print-directory fmt-check
  run "pfm: lint-new (golangci-lint, changed lines)" -- make -C "$d" --no-print-directory lint-new
  # The architecture ratchet (C1–C21 vs pfm/.arch/). Its own broken state
  # is rc 2 (an enumerator or grep that could not run), never a PASS.
  run "pfm: architecture ratchet" -- bash "$d/scripts/arch-check.sh"
  # The gate scripts' own fixture suites: a ratchet nobody tests is trusted
  # on faith. Each prints "N passed, M failed" and is non-zero on any FAIL.
  run "pfm: gate-script self-tests" -- bash -c 'for t in "$1"/scripts/*_test.sh; do echo "== $t"; bash "$t" || exit 1; done' _ "$d"
}

checks_pfm_history() { # timing base, current run; print newest usable unit stream
  local base="$1" current="$2" candidate
  [[ -d "$base" ]] || return 0
  while IFS= read -r candidate; do
    [[ "$candidate" == "$current/unit.json" ]] && continue
    if jq -s -e 'any(.[]; .Test != null)' "$candidate" >/dev/null 2>&1; then
      printf '%s\n' "$candidate"
      return 0
    fi
  done < <(find "$base" -maxdepth 2 -type f -path '*/run.*/unit.json' -printf '%T@ %p\n' | sort -nr | cut -d' ' -f2-)
}

# checks_pfm_profile_pointers <go-test.json> <profile dir> <FAILURES before the run>: under
# go_test_report's block, each failing package's profile bundles (profile-report.sh failures). A
# failed run whose stream names no failing package (NO TEST EVENTS, an unreadable stream) or a
# report that could not be built still points at the profile root, never at nothing.
checks_pfm_profile_pointers() {
  local json="$1" profile="$2" before="$3" out rc
  if out="$(bash "$REPO_ROOT/infra/fence/profile-report.sh" failures "$json" "$profile" 2>&1)"; then rc=0; else rc=$?; fi
  [[ -z "$out" ]] || printf '%s\n' "$out"
  (( rc == 0 )) || printf '  PROFILE failures NOT REPORTED — profile-report.sh failures exit %s\n' "$rc"
  if (( rc != 0 )) || { [[ "$out" != *'PROFILE '* ]] && (( FAILURES > before )); }; then
    printf '  PROFILE index %s/\n' "$profile"
  fi
}

# checks_gate_fixture <kind> <run dir>: one deliberately broken step of the instrument's own proof
# (gate_run registers the five only under PFM_GATE_FIXTURES=1): go-fail, go-hang and go-slow run
# internal/testjail/testdata/profilefixture, each profiling into its own root <run>/profile/fixture-<kind>
# so the failure pointers name only that fixture's bundles, never a sibling's;
# shell-fail and shell-hang are the scripts under infra/fence/gate-fixtures/. Every kind is red by
# design, and a go-slow step is ended by its bound, never by this function.
checks_gate_fixture() {
  local kind="$1" run_dir="$2" mode timeout json before="$FAILURES"
  case "$kind" in
    shell-fail|shell-hang)
      info "\$ bash infra/fence/gate-fixtures/$kind.sh"
      bash "$REPO_ROOT/infra/fence/gate-fixtures/$kind.sh" || fail_step "fixture: $kind red (expected)"
      return ;;
    go-fail) mode=fail; timeout=2m ;;
    go-hang) mode=hang; timeout=20s ;;
    go-slow) mode=slow; timeout=5m ;;
    *) fail_step "fixture: unknown kind '$kind'"; return ;;
  esac
  json="$run_dir/fixture-$kind.json"
  local root="$run_dir/profile/fixture-$kind"
  local -x PFM_PROFILE_FIXTURE="$mode" PFM_TEST_ARTIFACT_DIR="$root"
  info "\$ go -C pfm test -count=1 -json -timeout $timeout ./internal/testjail/testdata/profilefixture/ (PFM_PROFILE_FIXTURE=$mode)"
  go -C "$REPO_ROOT/pfm" test -count=1 -json -timeout "$timeout" ./internal/testjail/testdata/profilefixture/ > "$json" \
    || fail_step "fixture: go $mode red (expected)"
  go_test_report "$json"
  checks_pfm_profile_pointers "$json" "$root" "$before"
}

# checks_tracked_view <cmd...>: the go-test steps' door to the tree under test — in the fence the
# command sees it without its git-ignored paths and file-less untracked directories, as a CI checkout
# holds it (infra/fence/tracked-view.sh), so no jail test passes or fails on a host-only file.
# In a followed gate (checks_gate_view) it hides what the running step is blind to as well.
checks_tracked_view() { bash "$REPO_ROOT/infra/fence/tracked-view.sh" "$REPO_ROOT" -- "$@"; }

# checks_gate_view <step> <command> [args...]: one step of a followed gate (infra/fence/steps.sh), run as its
# row in infra/fence/gate-blind.tsv says: whole in a view without what it is blind to, or with that view for
# the commands it hands checks_tracked_view; a step without a row runs on the tree as it is.
checks_gate_view() {
  local step="$1" steps view rest
  shift
  while IFS=$'\t' read -r steps view rest; do
    [[ "$steps" != '#'* && "$step" =~ ^($steps)$ ]] || continue
    if [[ "$view" == inside ]]; then
      local -x TRACKED_VIEW_STEP="$step"
      "$@"
      return
    fi
    [[ "$(type -t "$1")" == file ]] || set -- bash "$REPO_ROOT/scripts/check/catalogue.sh" "$@"
    bash "$REPO_ROOT/infra/fence/tracked-view.sh" --step "$step" "$REPO_ROOT" -- "$@"
    return
  done < "$REPO_ROOT/infra/fence/gate-blind.tsv"
  "$@"
}

# checks_load_sampled <load file> <cmd...>: the command with the CPU load sampled into the file for its whole
# span, stopped only once it has returned, so the timing check finds a load row at its stream's end.
checks_load_sampled() {
  local load="$1" load_pid load_rc rc=0
  shift
  bash "$REPO_ROOT/pfm/scripts/test-shard.sh" sample --out "$load" &
  load_pid=$!
  "$@" || rc=$?
  kill -TERM "$load_pid" 2>/dev/null || true # already gone: its exit status below says why
  if wait "$load_pid"; then load_rc=0; else load_rc=$?; fi
  (( load_rc == 0 )) || printf '  PROFILE %s NOT RECORDED — test-shard.sh sample exit %s (its stderr above)\n' "${load##*/}" "$load_rc"
  return "$rc"
}

# checks_pfm_unit_timing <pfm dir> <run dir> <pfm.unit|pfm.unit-proof> <FAILURES before the step>: the budget of
# the unit suite, whose tests two steps run at once: the jail tests (pfm.unit) and the unit tests
# (pfm.unit-proof). Each leaves timing.{step}, green or red, before it looks for the other's, so the one that
# ends last always sees both and judges the two streams as one suite (unit.tsv). Alone (the other still runs, is
# red, or a slice left it out) a step judges its own stream ({its own}.tsv) and names what it did not judge.
checks_pfm_unit_timing() {
  local d="$1" run_dir="$2" step="$3" before="$4" other without word=green out own streams partial=()
  local unit="$run_dir/unit.json" proof="$run_dir/unit-proof/tests.json"
  case "$step" in
    pfm.unit) other=pfm.unit-proof; without='the unit tests'; own="$unit"; out="unit-jail.tsv"; partial=(--partial) ;;
    pfm.unit-proof) other=pfm.unit; without='the jail tests'; own="$proof"; out="unit-proof.tsv" ;;
  esac
  (( FAILURES == before )) || word=red
  if ! printf '%s\n' "$word" > "$run_dir/timing.$step"; then
    fail_step "pfm: test timing (budget) — $run_dir/timing.$step could not be written, so $other cannot judge both"; return
  fi
  word="$(cat "$run_dir/timing.$other" 2>/dev/null)" || word=absent # not ended yet, or not part of this run
  if [[ "$word" == green ]]; then
    streams=("$unit" "$proof"); out=unit.tsv; partial=()
  else
    streams=("$own")
    if [[ "$word" == red ]]; then info "TIMING GAP $without are not judged here: $other is red and says why"
    elif [[ "$word" == kept ]]; then info "TIMING GAP $without are not judged here: $other ran none, every package is kept"
    else info "TIMING GAP $without are not judged here: $other has not ended. Ending last it judges both; left out of this run, it leaves them unrun"; fi
  fi
  [[ -z "${PFM_FENCE_GATE_PROOF_KEPT:-}" ]] || partial=(--partial) # a kept package has no test in the proof's stream
  run "pfm: test timing (budget)" -- bash "$d/scripts/test-timing.sh" --check --suite unit \
    --resources "$run_dir/resources.tsv" "${partial[@]}" --out "$run_dir/$out" "${streams[@]}"
}

# checks_pfm_unit: the jail tests (*_jail_test.go) alone, by name; the unit tests of the same binaries are
# checks_pfm_unit_proof's.
checks_pfm_unit() { # pfm dir, run dir, optional already-read TESTFLAGS
  local d="$1" run_dir="$2" flags_text="${3:-}" timing_base history before="$FAILURES"
  local testflags=() shard_args=()
  # Every test process of the run leaves profile/<label>.<pid>/ (internal/testjail).
  local -x PFM_TEST_ARTIFACT_DIR="$run_dir/profile"
  if [[ -z "$flags_text" ]] && ! flags_text="$(make -s -C "$d" --no-print-directory testflags)"; then
    fail_step "pfm: TESTFLAGS could not be read from Makefile"; return
  fi
  read -r -a testflags <<< "$flags_text"
  timing_base="${PFM_TEST_TIMING_DIR:-$TMP_BASE/timing}"
  history="$(checks_pfm_history "$timing_base" "$run_dir")"
  [[ -z "$history" ]] || shard_args=(--history "$history")
  # Positional arguments keep flags and output paths out of shell code.
  # The JSON is retained even on failure; timing is a separate verdict.
  # -tags jail: the flags of the proof's own go test, so one compile serves both steps; internal/testjail
  # admits such a binary only in the fence or on a hosted runner.
  run "pfm: go test" -- checks_tracked_view bash "$d/scripts/test-shard.sh" run --out "$run_dir/unit.json" "${shard_args[@]}" --jail -- -tags jail "${testflags[@]}"
  go_test_report "$run_dir/unit.json"
  checks_pfm_profile_pointers "$run_dir/unit.json" "$run_dir/profile" "$before"
  skip_gate "pfm: skipped tests are all listed (unit)" "$run_dir/unit.json"
  checks_pfm_unit_timing "$d" "$run_dir" pfm.unit "$before"
}

# checks_pfm_e2e <pfm dir> <run dir>: the tagged e2e rows (dev.sh pfm_e2e_rows), profiled into
# <run dir>/profile, with the CPU load sampled into e2e.load.
checks_pfm_e2e() {
  local d="$1" run_dir="$2" before="$FAILURES"
  local -x PFM_TEST_ARTIFACT_DIR="$run_dir/profile"
  checks_load_sampled "$run_dir/e2e.load" pfm_e2e_rows "$d" "$run_dir"
  checks_pfm_profile_pointers "$run_dir/e2e.json" "$run_dir/profile" "$before"
}

# The tests the gate's race step runs under -race: the race regressions, as <package dir under pfm/> <Test> lines. A test that guards a race joins here; the step
# demands a pass event of each, so a rename here or there is a red step, never "no tests to run".
CHECKS_PFM_RACE_TESTS='internal/installer TestClaudeMCPLockProtectsSlowBackup
internal/installer TestMCPWritePreservesAnEditDuringBackup
internal/store TestClearNameReservationsAreUniqueAcrossCaches'

# checks_pfm_proof_unjudged <run dir> <red|kept>: how a proof ended that left no stream to judge, which pfm.unit must read.
checks_pfm_proof_unjudged() {
  printf '%s\n' "$2" > "$1/timing.pfm.unit-proof" || printf '  TIMING %s not written\n' "$1/timing.pfm.unit-proof"
}

# checks_pfm_unit_proof <pfm dir> <run dir> [TESTFLAGS]: every unit test of the module, its one run in the gate,
# under scripts/unit-proof.sh's hostile ambient and syscall trace, its out directory {run dir}/unit-proof.
# Its FAIL (a failing test, a reach row, a missing-tool skip) or ERROR (it could not look) fails the
# step with the verdict line and the first 40 reach rows; go_test_report names each failing test in the
# step log, there where the run directory is gone.
# PFM_FENCE_GATE_PROOF_KEPT, import paths, are left out: scripts/check holds a verdict of theirs that still
# stands. A followed gate also gets {out}/built.json, what every package's test binary is built of.
checks_pfm_unit_proof() {
  local d="$1" run_dir="$2" flags_text="${3:-}" out="$2/unit-proof" rc=0 verdict before="$FAILURES" listed pkgs=()
  head_ "pfm — unit proof (scripts/unit-proof.sh)"
  if [[ -n "${PFM_FENCE_GATE_PROOF_KEPT:-}" ]]; then
    if ! listed="$(go -C "$d" list ./... 2>"$run_dir/unit-proof.list.err")"; then # its notes are no package names
      fail_step "pfm: unit proof NOT RUN — go list failed: $(tail -n 1 "$run_dir/unit-proof.list.err")"
      checks_pfm_proof_unjudged "$run_dir" red; return
    fi
    mapfile -t pkgs < <(grep -Fxv -f <(tr ' ' '\n' <<< "$PFM_FENCE_GATE_PROOF_KEPT") <<< "$listed")
    if (( ${#pkgs[@]} == 0 )); then
      ok "pfm: unit proof — every package kept"
      checks_pfm_proof_unjudged "$run_dir" kept; return
    fi
  fi
  if [[ -z "$flags_text" ]] && ! flags_text="$(make -s -C "$d" --no-print-directory testflags)"; then
    fail_step "pfm: TESTFLAGS could not be read from Makefile"
    checks_pfm_proof_unjudged "$run_dir" red; return
  fi
  # The proof profiles into its out directory, where its binaries may write; the run's profile index lists it.
  mkdir -p "$run_dir/profile" && ln -sfn ../unit-proof/profile "$run_dir/profile/unit-proof" ||
    printf '  PROFILE unit-proof NOT INDEXED — no link %s\n' "$run_dir/profile/unit-proof"
  UNIT_PROOF_TESTFLAGS="$flags_text${PFM_FENCE_TEST_COUNT:+ -count=$PFM_FENCE_TEST_COUNT}" \
    checks_load_sampled "$run_dir/unit-proof.load" \
    bash "$d/scripts/unit-proof.sh" --out "$out" "${pkgs[@]}" >"$run_dir/unit-proof.log" 2>&1 || rc=$?
  if [[ -n "${PFM_FENCE_GATE_FOLLOW:-}" ]]; then # -tags jail: the binaries the fence and a hosted runner build
    go -C "$d" list -e -tags jail -test -deps -json=ImportPath,Dir,Deps,EmbedFiles,TestEmbedFiles,XTestEmbedFiles ./... > "$out/built.json" ||
      rm -f -- "$out/built.json" # without it no package's verdict is kept
  fi
  verdict="$(grep '^UNIT-PROOF ' "$run_dir/unit-proof.log" | tail -n 1)"
  sed -n '/^  PROFILE /p' "$run_dir/unit-proof.log" # the sampler's own complaint, printed into the log with the rest
  if (( rc == 0 )); then ok "pfm: unit proof — $verdict"
  else
    info "first 40 reach rows of $out/reach.tsv (package, kind, target, count):"
    head -n 40 "$out/reach.tsv" 2>&1 | cut -f1-4
    fail_step "pfm: unit proof exit $rc — ${verdict:-no verdict line} (log $run_dir/unit-proof.log)"
  fi
  if [[ ! -e "$out/tests.json" ]]; then
    (( rc != 0 )) || fail_step "pfm: unit proof — it passed and left no $out/tests.json"
    checks_pfm_proof_unjudged "$run_dir" red
    return # no test ran: the verdict above says why
  fi
  go_test_report "$out/tests.json"
  checks_pfm_profile_pointers "$out/tests.json" "$out/profile" "$before"
  skip_gate "pfm: skipped tests are all listed (unit proof)" "$out/tests.json"
  [[ ! -e "$run_dir/unit-proof.load" ]] || mv "$run_dir/unit-proof.load" "$out/tests.load"
  checks_pfm_unit_timing "$d" "$run_dir" pfm.unit-proof "$before"
}

checks_pfm_race() {
  checks_module_race "$1" "$2" pfm github.com/rezzminator/professor/pfm "$CHECKS_PFM_RACE_TESTS"
}

# checks_module_race <module dir> <run dir> <scope> <module name> <package/Test lines>
# JSON and optional process profiles are distinct per module. A tool/build/race failure
# remains red even when another package supplies every named pass event.
checks_module_race() {
  local d="$1" run_dir="$2" scope="$3" module="$4" tests="$5" stem=race
  [[ "$scope" == pfm ]] || stem="$scope-race"
  local json="$run_dir/$stem.json" before="$FAILURES" regex pkgs=() pkg test passed missing="" n=0 total=0
  local -x PFM_TEST_ARTIFACT_DIR="$run_dir/profile/$stem"
  need_tool gcc "$scope" || return 1
  regex="^($(awk '{print $2}' <<< "$tests" | paste -sd'|' -))\$"
  while read -r pkg; do pkgs+=("./$pkg/"); done < <(awk '{print $1}' <<< "$tests" | awk '!seen[$0]++')
  run "$scope: go test -race (race regressions)" -- checks_tracked_view bash -c '
    CGO_ENABLED=1 go -C "$1" test -race -count="$PFM_FENCE_TEST_COUNT" -json -timeout "$PFM_FENCE_RACE_TIMEOUT" -run "$2" "${@:4}" > "$3"
  ' _ "$d" "$regex" "$json" "${pkgs[@]}"
  go_test_report "$json"
  checks_pfm_profile_pointers "$json" "$run_dir/profile/$stem" "$before"
  passed="$(jq -r 'select(.Action=="pass" and .Test != null) | .Package + " " + .Test' "$json" 2>/dev/null)" || passed=""
  while read -r pkg test; do
    total=$((total + 1))
    grep -Fxq "$module/$pkg $test" <<< "$passed" && continue
    n=$((n + 1)); missing+="${missing:+, }$pkg $test"
  done <<< "$tests"
  (( n == 0 )) || fail_step "$scope: race — $n of $total named test(s) never passed: $missing"
}

# The RUN DIR line: a test run's caller reads the run dir it made from the output's last line,
# `RUN DIR: <absolute host path>`, never by guessing the newest run.* (a gate from another tree
# writes under another base). Each timing_run_dir caller records its run dir with timing_run_note;
# dev.sh's EXIT trap prints it with timing_run_report, after every other line.
timing_run_note() { TIMING_RUN_LAST="$1"; }

# timing_run_host_path <run dir>: the run dir's host path. Inside the fence the base
# PFM_TEST_TIMING_DIR (/pfm-timing) is the bind of PFM_TEST_TIMING_HOST (dev.sh iso); with that
# unset, or a run dir outside the base, the path is already the host's and is printed as is.
timing_run_host_path() {
  local run="$1"
  if [[ -n "${PFM_TEST_TIMING_HOST:-}" && -n "${PFM_TEST_TIMING_DIR:-}" && "$run" == "$PFM_TEST_TIMING_DIR"/* ]]; then
    printf '%s/%s\n' "$PFM_TEST_TIMING_HOST" "${run#"$PFM_TEST_TIMING_DIR"/}"
  else
    printf '%s\n' "$run"
  fi
}

# timing_run_report: dev.sh's EXIT trap. A run that made a run dir prints `RUN DIR: <host path>`;
# under dev.sh iso (PFM_TEST_RUN_NOTE set) it writes the host path to that note instead, and the host
# dev.sh — whose own lines (the gate-history ingest, its footer) come after the container's — prints
# the note it handed in (TIMING_RUN_NOTE) and removes it. No run dir made, no line. BROKEN STATE: a
# note that cannot be written is a stderr line naming it, and the fence prints the line itself.
timing_run_report() {
  local path=""
  if [[ -n "${TIMING_RUN_LAST:-}" ]]; then
    path="$(timing_run_host_path "$TIMING_RUN_LAST")"
    if [[ -n "${PFM_TEST_RUN_NOTE:-}" ]]; then
      if printf '%s\n' "$path" 2>/dev/null > "$PFM_TEST_RUN_NOTE"; then return 0; fi
      echo "timing_run_report: the run-dir note $PFM_TEST_RUN_NOTE could not be written — the host cannot repeat the RUN DIR line" >&2
    fi
  elif [[ -n "${TIMING_RUN_NOTE:-}" ]]; then
    [[ ! -s "$TIMING_RUN_NOTE" ]] || path="$(head -n 1 "$TIMING_RUN_NOTE")"
    rm -f "$TIMING_RUN_NOTE"
  fi
  [[ -z "$path" ]] || printf 'RUN DIR: %s\n' "$path"
}

checks_pfm_test() {
  local d="$1" flags_text timing_base timing_run
  # -count=1 is not optional: without it a package whose inputs are unchanged
  # reports `ok  (cached)`, and this gate would call a run it never watched a
  # pass. -timeout 30m bounds a hang while letting a loaded host finish: the
  # longest package (cmd/pfm) measured 133.5s in the fence, and the 10m
  # default leaves too little headroom under host contention.
  if ! flags_text="$(make -s -C "$d" --no-print-directory testflags)"; then
    fail_step "pfm: TESTFLAGS could not be read from Makefile"; return
  fi
  timing_base="${PFM_TEST_TIMING_DIR:-$TMP_BASE/timing}"
  if ! timing_run="$(timing_run_dir "$timing_base")"; then
    fail_step "pfm: timing run directory could not be created under $timing_base"; return
  fi
  timing_run_note "$timing_run"
  checks_pfm_unit "$d" "$timing_run" "$flags_text"
  checks_pfm_unit_proof "$d" "$timing_run" "$flags_text"
  checks_pfm_e2e "$d" "$timing_run"
}

gate_wall_ceil() { # gate_wall_ceil <seconds>: the wall rounded up to a whole second
  awk -v w="$1" 'BEGIN { printf "%d", (w==int(w) ? w : int(w)+1) }'
}

# gate_budget_params <target> <budget file>: reads the file's tolerance, fail_factor and the
# target's row into GATE_BUDGET_TOLERANCE, GATE_BUDGET_FAIL_FACTOR and GATE_BUDGET_VALUE (empty
# when the target has no row). A file that cannot be judged returns 1 with GATE_BUDGET_REASON set.
gate_budget_params() {
  local target="$1" budgets="$2"
  GATE_BUDGET_TOLERANCE="" GATE_BUDGET_FAIL_FACTOR="" GATE_BUDGET_VALUE="" GATE_BUDGET_REASON=""
  if [[ ! -r "$budgets" ]]; then
    GATE_BUDGET_REASON="budget file unreadable: $budgets"
    return 1
  fi
  GATE_BUDGET_TOLERANCE="$(awk '$1=="tolerance:" {print $2; exit}' "$budgets")"
  GATE_BUDGET_FAIL_FACTOR="$(awk '$1=="fail_factor:" {print $2; exit}' "$budgets")"
  GATE_BUDGET_VALUE="$(awk -v want="$target" '$1=="gate:" {inside=1; next} /^[a-z]/ {inside=0} inside && $1==want ":" {print $2; exit}' "$budgets")"
  GATE_BUDGET_TOLERANCE="$(fence_config_resolve "$GATE_BUDGET_TOLERANCE")" || return 1
  GATE_BUDGET_FAIL_FACTOR="$(fence_config_resolve "$GATE_BUDGET_FAIL_FACTOR")" || return 1
  GATE_BUDGET_VALUE="$(fence_config_resolve "$GATE_BUDGET_VALUE")" || return 1
  if [[ -z "$GATE_BUDGET_TOLERANCE" ]]; then
    GATE_BUDGET_REASON="no tolerance in $budgets"
    return 1
  fi
  if [[ ! "$GATE_BUDGET_TOLERANCE" =~ ^[0-9]+(\.[0-9]+)?$ ]]; then
    GATE_BUDGET_REASON="invalid tolerance $GATE_BUDGET_TOLERANCE in $budgets"
    return 1
  fi
  if [[ -z "$GATE_BUDGET_FAIL_FACTOR" ]]; then
    GATE_BUDGET_REASON="no fail_factor in $budgets"
    return 1
  fi
  if [[ ! "$GATE_BUDGET_FAIL_FACTOR" =~ ^[0-9]+(\.[0-9]+)?$ ]] || ! awk -v f="$GATE_BUDGET_FAIL_FACTOR" 'BEGIN { exit !(f > 0) }'; then
    GATE_BUDGET_REASON="invalid fail_factor $GATE_BUDGET_FAIL_FACTOR in $budgets"
    return 1
  fi
}

# gate_budget_verdict <target> <wall seconds> [budget file] [attribution]: prints the verdict
# line, returns 1 when red (never for a wall time), and leaves PASS, WARN, UNPINNED or ERROR in BUDGET_VERDICT (gate_run sets FILTERED for a slice).
# attribution is test-contention.sh's `<WORD><TAB><evidence>` line for the run: an over-limit line
# ends with it.
gate_budget_verdict() {
  local target="$1" wall="$2" budgets="${3:-$REPO_ROOT/infra/fence/gate-budget.yml}" attribution="${4:-}"
  local value limit fail_limit name="gate($target)" word="" suffix=""
  if [[ -n "$attribution" ]]; then
    word="${attribution%%$'\t'*}"
    case "$word" in
      CONTENTION|CODE|'not measured') suffix=" · attribution $word (${attribution#*$'\t'})" ;;
      *) word='not measured'; suffix=" · attribution not measured (attribution unreadable: ${attribution//$'\t'/ })" ;;
    esac
  fi
  BUDGET_VERDICT=ERROR
  if ! gate_budget_params "$target" "$budgets"; then
    printf 'budget: ✗ %s — %s\n' "$name" "$GATE_BUDGET_REASON"
    return 1
  fi
  value="$GATE_BUDGET_VALUE"
  if [[ ! "$wall" =~ ^[0-9]+(\.[0-9]+)?$ ]]; then
    printf 'budget: ✗ %s — no wall time read (got %s); the gate table is missing or has no STEPS row\n' "$name" "${wall:-nothing}"
    return 1
  fi
  wall="$(gate_wall_ceil "$wall")"
  if [[ -z "$value" ]]; then
    printf 'budget: ✗ %s — UNBUDGETED: no row in %s (add one, `unpinned` until three green runs)\n' "$name" "$(basename "$budgets")"
    return 1
  fi
  if [[ "$value" == unpinned ]]; then
    BUDGET_VERDICT=UNPINNED
    printf 'budget: %s unpinned — recorded, not judged: %ss\n' "$name" "$wall"
    return 0
  fi
  if [[ ! "$value" =~ ^[0-9]+$ ]]; then
    printf 'budget: ✗ %s — invalid budget %s in %s\n' "$name" "$value" "$budgets"
    return 1
  fi
  limit="$(awk -v v="$value" -v t="$GATE_BUDGET_TOLERANCE" 'BEGIN { printf "%d", v * t }')"
  fail_limit="$(awk -v l="$limit" -v f="$GATE_BUDGET_FAIL_FACTOR" 'BEGIN { printf "%d", l * f }')"
  # A wall time measures the machine as much as the code, so it is never red: past the
  # fail limit it is a WARN naming that limit.
  if (( wall > fail_limit )); then
    BUDGET_VERDICT=WARN
    printf 'budget: ⚠ %s — %ss over the fail limit %ss (limit %ss ×%s)%s\n' "$name" "$wall" "$fail_limit" "$limit" "$GATE_BUDGET_FAIL_FACTOR" "$suffix"
    return 0
  fi
  if (( wall > limit )); then
    BUDGET_VERDICT=WARN
    printf 'budget: ⚠ %s — %ss over limit %ss; fail limit %ss (budget %ss ×%s ×%s)%s\n' "$name" "$wall" "$limit" "$fail_limit" "$value" "$GATE_BUDGET_TOLERANCE" "$GATE_BUDGET_FAIL_FACTOR" "$suffix"
    return 0
  fi
  BUDGET_VERDICT=PASS
  printf 'budget: ✓ %s — %ss within %ss (budget %ss ×%s)\n' "$name" "$wall" "$limit" "$value" "$GATE_BUDGET_TOLERANCE"
}

# gate_write_meta <run dir> <target> <started> <finished>: gate.meta, key<TAB>value; a value that
# cannot be read is "NA <reason>", never an empty or a made-up one.
gate_write_meta() {
  local run_dir="$1" target="$2" started="$3" finished="$4" commit dirty jobs heavy_jobs out
  if commit="$(repo_git rev-parse --short=12 HEAD 2>&1)"; then :; else commit="NA git rev-parse failed: ${commit//$'\n'/ }"; fi
  if out="$(repo_git status --porcelain 2>&1)"; then
    if [[ -z "$out" ]]; then dirty=0; else dirty="$(printf '%s\n' "$out" | wc -l | tr -d ' ')"; fi
  else dirty="NA git status failed: ${out//$'\n'/ }"; fi
  if jobs="$(steps_jobs 2>&1)"; then :; else jobs="NA ${jobs//$'\n'/ }"; fi
  if heavy_jobs="$(steps_heavy_jobs 2>&1)"; then :; else heavy_jobs="NA ${heavy_jobs//$'\n'/ }"; fi
  {
    printf 'target\t%s\ncommit\t%s\ndirty_files\t%s\n' "$target" "$commit" "$dirty"
    printf 'started\t%s\nfinished\t%s\n' "$started" "$finished"
    printf 'fixtures\t%s\nsteps_bound_s\t%s\n' "$([[ "${PFM_GATE_FIXTURES:-}" == 1 ]] && echo 1 || echo 0)" "${STEPS_BOUND_S:-$PFM_FENCE_STEP_DEFAULT_S}"
    printf 'steps_jobs\t%s\nsteps_heavy_jobs\t%s\n' "$jobs" "$heavy_jobs"
    # The live runs in the shared fence container when this one started, itself included
    # (infra/fence/shared-run.sh); NA outside it.
    printf 'profile\t%s\ncpus\t%s\nmem\t%s\ncpuset\t%s\ngomaxprocs\t%s\npids\t%s\n' "${PFM_FENCE_PROFILE:-NA}" "${PFM_FENCE_CPUS:-NA}" "${PFM_FENCE_MEM:-NA}" "${PFM_FENCE_CPUSET:-}" "${GOMAXPROCS:-inherited}" "${PFM_FENCE_PIDS:-NA}"
    printf 'concurrent_runs\t%s\n' "${PFM_FENCE_CONCURRENT:-NA not in the shared fence}"
  } > "$run_dir/gate.meta"
}

checks_templates_mirrors() {
  checks_templates_mirrors_generate
  checks_templates_mirrors_marker
  checks_templates_mirrors_roster
  checks_templates_mirrors_opencode
  checks_templates_output_styles
}

# gate_resources_stop <sampler pid> <run dir>: stops the gate's resource sampler and says when its
# record is missing — the judge then reads "not measured", never a quiet pass.
gate_resources_stop() {
  local pid="$1" run_dir="$2" rc attempt
  # sampler.sh emits its header only once every stop is held for it; a stop during bootstrap
  # would end it with no record after a very short steps_run.
  for ((attempt=0; attempt<PFM_FENCE_SAMPLER_READY_TICKS; attempt++)); do
    [[ -s "$run_dir/resources.tsv" ]] && break
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.1
  done
  if [[ ! -s "$run_dir/resources.tsv" ]] && kill -0 "$pid" 2>/dev/null; then
    printf 'PROFILE resources NOT RECORDED — sampler readiness timed out\n'
    kill -KILL "$pid" 2>/dev/null || true
  else
    # Asked again each second, and bounded: a sampler that ignores its stop never holds the gate.
    for ((attempt = 0; attempt < PFM_FENCE_SAMPLER_READY_TICKS * 12; attempt++)); do
      ((attempt % 10)) || kill -TERM "$pid" 2>/dev/null || true
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.1
    done
    if kill -KILL "$pid" 2>/dev/null; then printf 'PROFILE resources: sampler.sh ignored every stop and was killed\n'; fi
  fi
  if wait "$pid"; then rc=0; else rc=$?; fi
  if (( rc != 0 )); then
    printf 'PROFILE resources NOT RECORDED — sampler.sh exit %s (its stderr above)\n' "$rc"
  elif [[ ! -s "$run_dir/resources.tsv" ]]; then
    printf 'PROFILE resources NOT RECORDED — sampler.sh left no %s\n' "$run_dir/resources.tsv"
  fi
}

# gate_attribution <pfm dir> <run dir>: the judge's `<WORD><TAB><evidence>` line for the whole
# run; a judge that fails or prints no verdict line is `not measured` with what it said.
gate_attribution() {
  local d="$1" run_dir="$2" out line
  if out="$(bash "$d/scripts/test-contention.sh" window --resources "$run_dir/resources.tsv" 2>&1)"; then
    while IFS= read -r line; do
      if [[ "$line" =~ ^(CONTENTION|CODE|not\ measured)$'\t' ]]; then printf '%s\n' "$line"; return 0; fi
    done <<< "$out"
    printf 'not measured\tjudge failed: no verdict line in: %s\n' "${out//$'\n'/ }"
    return 0
  fi
  printf 'not measured\tjudge failed: %s\n' "${out//$'\n'/ }"
}

gate_run() { # pfm, templates, or all
  local target="${1:-all}" d="$REPO_ROOT/pfm" base run_dir row stem f step_rc=0 budget_rc=0 derived=0 started
  local gate_pid sampler_pid attribution summary_rc knob knob_rc filter=""
  case "$target" in pfm|templates|all) ;; *) printf 'gate_run: unknown target: %s\n' "$target" >&2; return 2 ;; esac
  if [[ "$target" == pfm || "$target" == all ]]; then
    need_tool go pfm || return 1
    need_tool make pfm || return 1
    need_tool jq pfm || return 1
  fi
  if [[ "$target" == templates || "$target" == all ]]; then
    need_tool go templates || return 1
    need_tool node templates || return 1
  fi
  base="${PFM_TEST_TIMING_DIR:-$TMP_BASE/timing}"
  if ! run_dir="$(timing_run_dir "$base")"; then
    fail_step "gate: timing run directory could not be created under $base"
    return 1
  fi
  timing_run_note "$run_dir"
  for knob in PFM_GATE_ONLY PFM_GATE_SKIP; do
    [[ -n "${!knob:-}" ]] || continue
    knob_rc=0; [[ "" =~ ^(${!knob})$ ]] || knob_rc=$? # errexit-safe: a sourcing caller may run set -e
    (( knob_rc != 2 )) || { fail_step "gate: $knob is not an extended regex: ${!knob}"; return 1; }
    filter="$filter $knob=${!knob}"
  done
  steps_reset || return 1
  if [[ "$target" == pfm || "$target" == all ]]; then
    # Longest first: a step starts as soon as a slot is free, in registration order, so the steps
    # that outlast every other open the gate and none is left to run alone at its end.
    steps_add_heavy pfm.unit-proof checks_pfm_unit_proof "$d" "$run_dir" || return 1
    steps_add_heavy pfm.e2e checks_pfm_e2e "$d" "$run_dir" || return 1
    steps_add_heavy pfm.unit checks_pfm_unit "$d" "$run_dir" || return 1
    steps_add_heavy pfm.race checks_pfm_race "$d" "$run_dir" || return 1
    # The heavy static steps queue for the heavy slots the test steps free.
    steps_add_heavy pfm.lint-new run 'pfm: lint-new (golangci-lint, changed lines)' -- make -C "$d" --no-print-directory lint-new || return 1
    steps_add_heavy pfm.fmt-check run 'pfm: fmt-check (gofumpt + gci + golines)' -- make -C "$d" --no-print-directory fmt-check || return 1
    # Both test tiers, as checks_pfm_verify: untagged, then -tags jail.
    steps_add_heavy pfm.vet run 'pfm: go vet' -- bash -c 'go -C "$1" vet ./... && go -C "$1" vet -tags jail ./... && go -C "$1" vet -tags journey ./journey/...' _ "$d" || return 1
    steps_add_heavy pfm.vet-darwin run 'pfm: go vet (darwin/arm64)' -- env GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 \
      bash -c 'go -C "$1" vet ./... && go -C "$1" vet -tags jail ./... && go -C "$1" vet -tags journey ./journey/...' _ "$d" || return 1
    steps_add pfm.arch run 'pfm: architecture ratchet' -- bash "$d/scripts/arch-check.sh" || return 1
  fi
  if [[ "$target" == templates || "$target" == all ]]; then
    checks_templates_steps steps_add || return 1
  fi
  if [[ "$target" == pfm || "$target" == all ]]; then
    for f in "$d"/scripts/*_test.sh; do
      [[ -f "$f" ]] || { fail_step 'pfm: gate-script self-tests NOT RUN — no fixture suites found'; return 1; }
      stem="${f##*/}"; stem="${stem%_test.sh}"
      steps_add "pfm.self.${stem,,}" bash "$f" || return 1
    done
  fi
  if [[ "$target" == templates || "$target" == all ]]; then
    for f in "$REPO_ROOT"/infra/fence/tests/*_test.sh; do
      [[ -f "$f" ]] || { fail_step 'templates: fence self-tests NOT RUN — no fixture suites found'; return 1; }
      stem="${f##*/}"; stem="${stem%_test.sh}"
      steps_add "templates.fence.${stem,,}" bash "$f" || return 1
    done
  fi
  if [[ "${PFM_GATE_FIXTURES:-}" == 1 ]]; then
    for stem in go-fail go-hang go-slow shell-fail shell-hang; do
      steps_add "fixture.$stem" checks_gate_fixture "$stem" "$run_dir" || return 1
      case "$stem" in go-slow) steps_set_bound 45 || return 1 ;; shell-hang) steps_set_bound 5 || return 1 ;; esac
    done
  fi
  if [[ -n "$filter" ]] && (( ${#STEPS_NAMES[@]} == 0 )); then
    fail_step "gate: the filter matched no step:$filter"
    return 1
  fi
  started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  if ! gate_write_meta "$run_dir" "$target" "$started" 'NA running'; then
    fail_step "gate: cannot write $run_dir/gate.meta"
    return 1
  fi
  # The words of a `&` command expand in the forked child: read this shell's pid before the fork.
  gate_pid="$BASHPID"
  bash "$REPO_ROOT/infra/fence/sampler.sh" run --out "$run_dir/resources.tsv" --parent "$gate_pid" &
  sampler_pid=$!
  if steps_run "$run_dir"; then step_rc=0; else step_rc=$?; fi
  gate_resources_stop "$sampler_pid" "$run_dir"
  attribution="$(gate_attribution "$d" "$run_dir")"
  row="$(awk -F '\t' '$1=="STEPS" {print $3}' "$run_dir/gate.tsv" 2>/dev/null)"
  BUDGET_VERDICT=ERROR
  if [[ -n "$filter" ]]; then
    # The budget times the whole gate on the fence's cores; a slice is recorded, never judged.
    BUDGET_VERDICT=FILTERED; budget_rc=0
    printf 'budget: gate(%s) filtered —%s; recorded, not judged\n' "$target" "$filter"
  elif gate_budget_verdict "$target" "$row" "" "$attribution"; then budget_rc=0; else budget_rc=$?; fi
  if [[ "$row" =~ ^[0-9]+(\.[0-9]+)?$ ]]; then row="$(gate_wall_ceil "$row")"; else row=NA; fi
  if [[ -f "$run_dir/gate.tsv" ]] && ! printf 'BUDGET\t%s\t%s\n' "$BUDGET_VERDICT" "$row" >> "$run_dir/gate.tsv"; then
    fail_step "gate: cannot append the BUDGET row to $run_dir/gate.tsv"; budget_rc=1
  fi
  # The PROFILE block, profile.tsv and profile/INDEX.txt; a report that fails is named, the
  # gate's verdict stays the steps' and the budget's.
  if bash "$REPO_ROOT/infra/fence/profile-report.sh" summary "$run_dir"; then summary_rc=0; else summary_rc=$?; fi
  (( summary_rc == 0 )) || bad "PROFILE summary FAILED — profile-report.sh summary exit $summary_rc; no PROFILE block, profile.tsv or profile/INDEX.txt for $run_dir"
  # The unit-isolation measure under the PROFILE block: the unit-bundle tests counted by the worst thing each
  # touches (pfm/scripts/test-kinds.sh); a count that cannot be read is named, the verdict unchanged.
  if [[ "$target" == pfm || "$target" == all ]]; then
    if bash "$d/scripts/test-kinds.sh" "$d"; then :; else
      printf 'PROFILE kinds NOT RECORDED — test-kinds.sh exit %s (its line above)\n' "$?"
    fi
  fi
  if ! gate_write_meta "$run_dir" "$target" "$started" "$(date -u +%Y-%m-%dT%H:%M:%SZ)"; then
    fail_step "gate: cannot rewrite $run_dir/gate.meta"; budget_rc=1
  fi
  (( step_rc == 0 && budget_rc == 0 ))
}
