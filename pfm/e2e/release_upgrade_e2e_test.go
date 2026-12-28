//go:build e2e

package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/semver"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// e2eOldTag names the older release the release-upgrade e2e updates from;
// unset, the fifth-newest release tag of the source repository, never one
// older than e2eOldestUpdatable.
const e2eOldTag = "PFM_E2E_OLD_TAG"

// e2eOldestUpdatable is the oldest release this tree updates from: the retired
// lists ship empty, so an older host keeps state only a retirement cleared
// (stats-cache.json linked into the store before v0.84.0, plugin ids before
// {name}@professor before v0.86.0).
const e2eOldestUpdatable = "v0.86.0"

// failingDoctorSource is a file the rollback cases add to their candidate:
// the candidate installs normally, and its doctor reports one failure.
const failingDoctorSource = `package main

import (
	"fmt"
	"os"
)

func init() {
	for _, arg := range os.Args[1:] {
		if arg == "doctor" {
			fmt.Println("doctor: e2e candidate FAIL injected by the rollback case")
			fmt.Println("doctor: failures=1")
			os.Exit(3)
		}
	}
}
`

// TestUpdateFromReleasesE2E installs real releases — the previous one and an
// older one, each built from its own tag — and lets that release's own
// `pfm update` move the host to the tree under test. The updater that runs is
// the OLD binary (field reports #24, #34), so only a real old build proves the
// path adopters take; the updated host must then equal a fresh install of the
// candidate, so state an older release left behind is a failure.
func TestUpdateFromReleasesE2E(t *testing.T) {
	t.Parallel()
	requireE2EFence(t)
	tags := releaseTagsNewestFirst(t)
	candidate := upgradeCandidateTag(t, tags)
	for _, release := range []struct {
		name       string
		env        string
		index      int
		submodules bool // the host's clone has its plugin submodules initialised
	}{
		{"previous", e2ePreviousTag, 0, true},
		{"old", e2eOldTag, 4, false},
	} {
		t.Run(release.name, func(t *testing.T) {
			t.Parallel()
			holdUpgradeSlot(t)
			tag := releaseTagFor(t, tags, release.env, release.index)
			h, home := installBase(t, tag, tag, candidate, nil)
			if release.submodules {
				initSubmodules(t, h.repo)
			}
			result := h.pfm(home, "update", "--to", candidate, "--repo", h.repo)
			h.requireSuccess("update from "+tag, result)
			if !strings.Contains(result.stdout, "updated "+candidate) {
				t.Fatalf("update from %s output=%q, want target %s", tag, result.stdout, candidate)
			}
			h.requireVersion(home, candidate)
			h.assertInstalled(home)
			if !release.submodules {
				h.requireInstalledDoctor(h.pfm(home, "doctor"))
			}
			updated, err := h.snapshot(home)
			if err != nil {
				t.Fatalf("snapshot host updated from %s: %v", tag, err)
			}
			fresh := h.newHome(filepath.Join(home, e2eCanonicalPFM))
			h.requireSuccess("fresh install of "+candidate, h.pfm(fresh, "install", "--yes"))
			expected, err := h.snapshot(fresh)
			if err != nil {
				t.Fatalf("snapshot fresh install of %s: %v", candidate, err)
			}
			emptyHash := sha256.Sum256(nil)
			expected[e2eManagedRoot+"/update.lock"] = "file:" + hex.EncodeToString(emptyHash[:])
			canonicalPluginRecords(t, fresh, expected)
			canonicalPluginRecords(t, home, updated)
			differences, err := snapshotDifferences(expected, updated)
			if err != nil {
				t.Fatal(err)
			}
			if len(differences) != 0 {
				t.Fatalf("host updated from %s differs from a fresh install of %s; differing paths: %s\n%s",
					tag, candidate, strings.Join(differences, ", "), differenceBodies(fresh, home, differences))
			}
			if release.submodules {
				h.updatesPastRetiredCheckouts(home, tag, candidate)
				h.requireInstalledDoctor(h.pfm(home, "doctor"))
			}
		})
	}
}

// updatesPastRetiredCheckouts runs the update after the one from base to
// current, by the pfm that one installed, on a clone whose submodules were
// initialised at base: each plugin current no longer pins left its checkout
// behind. An edited one is kept and named; clean ones are moved out of the clone.
func (h *e2eHarness) updatesPastRetiredCheckouts(home, base, current string) {
	h.t.Helper()
	next := nextPatchTag(h.t, current)
	later := runGit(h.repo, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "fixture "+next)
	if later.err != nil {
		h.t.Fatalf("commit %s: %v: %s", next, later.err, later.stderr)
	}
	runGitFixture(h.t, h.repo, "tag", next, strings.TrimSpace(later.stdout))
	var left []string
	pinned := gitlinks(h.t, h.repo, current)
	for submodule := range gitlinks(h.t, h.repo, base) {
		if _, still := pinned[submodule]; !still {
			left = append(left, submodule)
		}
	}
	for _, submodule := range left {
		readme := filepath.Join(h.repo, submodule, e2eSubmoduleFile)
		if err := os.WriteFile(readme, []byte("edited\n"), 0o600); err != nil {
			h.t.Fatal(err)
		}
		refused := h.pfm(home, "update", "--to", next, "--repo", h.repo)
		h.t.Logf("%s: update with %s edited: %v: %s", base, submodule, refused.err, refused.stderr)
		want := "pfm update: refuse dirty worktree; " + filepath.Join(
			h.repo,
			submodule,
		) + " is the old checkout of a retired " +
			"plugin and stays where it is: it holds uncommitted changes — save what you need from it, move it out of the " +
			"clone, then run pfm update again\n"
		if refused.err == nil || refused.stderr != want {
			h.t.Fatalf("update with %s edited: err=%v stderr=%q, want %q", submodule, refused.err, refused.stderr, want)
		}
		if body, err := os.ReadFile(readme); err != nil || string(body) != "edited\n" {
			h.t.Fatalf("%s after the refusal = %q, %v; want the edit kept", readme, body, err)
		}
		h.requireVersion(home, current)
		runGitFixture(h.t, filepath.Join(h.repo, submodule), "checkout", "-q", "--", e2eSubmoduleFile)
	}
	result := h.pfm(home, "update", "--to", next, "--repo", h.repo)
	h.requireSuccess("update from "+current+" to "+next, result)
	for _, line := range strings.Split(result.stdout, "\n") {
		if strings.HasPrefix(line, "pfm update: ") || strings.HasPrefix(line, "updated ") {
			h.t.Logf("%s, then %s: %s", base, current, line)
		}
	}
	h.requireVersion(home, next)
	for _, submodule := range left {
		aside := filepath.Join(
			home,
			".local",
			"state",
			"pfm",
			"retired-plugins",
			filepath.Base(submodule),
			e2eSubmoduleFile,
		)
		if _, err := os.Stat(aside); err != nil {
			h.t.Fatalf("the old checkout %s was not set aside: %v", submodule, err)
		}
		if _, err := os.Lstat(filepath.Join(h.repo, submodule)); !errors.Is(err, os.ErrNotExist) {
			h.t.Fatalf("the old checkout %s is still in the clone: %v", submodule, err)
		}
	}
}

// TestUpdateRollbackRestoresTheHostE2E installs the tree under test from
// source and updates it to a candidate — the same tree plus a new
// machine-global rule — whose doctor fails. The rollback this tree's updater
// runs must leave the host exactly as it was: nothing the candidate installed
// stays behind (#24: hooks the candidate registered stranded in settings.json).
func TestUpdateRollbackRestoresTheHostE2E(t *testing.T) {
	t.Parallel()
	requireE2EFence(t)
	holdUpgradeSlot(t)
	base := upgradeCandidateTag(t, releaseTagsNewestFirst(t))
	candidate := nextPatchTag(t, base)
	h, home := installBase(t, "", base, candidate, map[string]string{
		"pfm/cmd/pfm/zz_e2e_failing_doctor.go":    failingDoctorSource,
		"templates/global/rules/e2e-candidate.md": "# E2E candidate rule\n",
	})
	if differences := h.updateRollsBack(home, base, candidate); len(differences) != 0 {
		t.Fatalf("rollback to %s did not restore the host; differing paths: %s\n%s",
			base, strings.Join(differences, ", "), differenceBodies("", home, differences))
	}
}

// TestUpdateRollbackFromPreviousReleaseE2E lets the previous release update
// to a candidate whose doctor fails. That release's rollback is frozen in it:
// it must restore its binary and source, claim no residue, and leave a host
// whose doctor reports no failure. State only the candidate knows, which no
// later fix can teach a released updater to remove, is logged, not asserted.
func TestUpdateRollbackFromPreviousReleaseE2E(t *testing.T) {
	t.Parallel()
	requireE2EFence(t)
	holdUpgradeSlot(t)
	tags := releaseTagsNewestFirst(t)
	tag := releaseTagFor(t, tags, e2ePreviousTag, 0)
	candidate := upgradeCandidateTag(t, tags)
	h, home := installBase(t, tag, tag, candidate, map[string]string{
		"pfm/cmd/pfm/zz_e2e_failing_doctor.go": failingDoctorSource,
	})
	if differences := h.updateRollsBack(home, tag, candidate, releasedHerdrClaudeFail); len(differences) != 0 {
		t.Logf("rollback to %s kept candidate state it cannot know: %s", tag, strings.Join(differences, ", "))
	}
	doctor := h.pfm(home, "doctor")
	var exit *exec.ExitError
	if doctor.err != nil && errors.As(doctor.err, &exit) && exit.ExitCode() == 3 &&
		failsOnlyOn(doctor.stdout, releasedHerdrClaudeFail) {
		t.Logf("doctor of the host rolled back to %s fails only on Herdr's Claude hook the candidate installed", tag)
		return
	}
	if doctor.err != nil && (!errors.As(doctor.err, &exit) || exit.ExitCode() != 1) {
		t.Fatalf("doctor of the host rolled back to %s: %v, want exit 0 or 1 (warnings); stdout=%q stderr=%q",
			tag, doctor.err, doctor.stdout, doctor.stderr)
	}
}

// unauthenticatedCodex is a Codex CLI installed but never logged in: its
// self-doctor fails (field report #13).
const unauthenticatedCodex = `#!/bin/sh
if [ "${1-}" = --version ]; then printf 'codex-cli 0.149.0\n'; exit 0; fi
if [ "${1-}" = queue ] && [ "${2-}" = --help ]; then exit 0; fi
if [ "${1-}" = doctor ] && [ "${2-}" = --help ]; then printf 'usage: codex doctor\n'; exit 0; fi
if [ "${1-}" = doctor ]; then printf 'auth: not logged in, run codex login\n'; exit 1; fi
if [ "${1-}" = login ]; then printf 'Not logged in\n'; exit 1; fi
if [ "$*" = 'mcp list --json' ]; then printf '[]\n'; exit 0; fi
exit 2
`

// standingWarning is what doctor says of the user's own ~/.local/bin/engine-sync,
// a warning no update clears.
const standingWarning = "~/.local/bin/engine-sync is not pfm's link — left unchanged"

// TestUpdateOnALivedInHostE2E lets the previous release update a host shaped
// like the field reports: Claude accounts selected through CLAUDE_CONFIG_DIR
// (#24), an ANTHROPIC_BASE_URL gateway (#34), a Codex CLI installed but not
// logged in and excluded with codex.homes: [] (#13), and a standing doctor
// warning before the update (#24). The update must land and leave the host's
// doctor with that warning alone.
func TestUpdateOnALivedInHostE2E(t *testing.T) {
	t.Parallel()
	requireE2EFence(t)
	holdUpgradeSlot(t)
	tags := releaseTagsNewestFirst(t)
	tag := releaseTagFor(t, tags, e2ePreviousTag, 0)
	candidate := upgradeCandidateTag(t, tags)
	h, home := installShapedBase(t, tag, tag, candidate, nil, func(h *e2eHarness, home string) {
		h.extraEnv = map[string]string{
			"CLAUDE_CONFIG_DIR":  filepath.Join(home, ".cc", "1"),
			"ANTHROPIC_BASE_URL": "http://127.0.0.1:9/gateway",
		}
		if err := testjail.WriteExecutable(
			filepath.Join(home, ".local", "bin", "codex"), []byte(unauthenticatedCodex), 0o700,
		); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(home, ".codex", "auth.json")); err != nil {
			t.Fatal(err)
		}
		config := h.readJSON(filepath.Join(home, "pfm.config.json"))
		// No Codex account: ask must name claude, or the config is refused.
		config["codex"] = map[string]any{"homes": []any{}}
		ask, _ := config["ask"].(map[string]any)
		if ask == nil {
			ask = map[string]any{}
		}
		ask["engine"] = "claude"
		config["ask"] = ask
		h.writeJSON(filepath.Join(home, "pfm.config.json"), config)
		if err := testjail.WriteExecutable(
			filepath.Join(home, ".local", "bin", "engine-sync"), []byte("#!/bin/sh\nexit 0\n"), 0o700,
		); err != nil {
			t.Fatal(err)
		}
	})
	before := h.pfm(home, "doctor")
	if !strings.Contains(before.stdout+before.stderr, standingWarning) {
		t.Fatalf("the %s host lacks its standing warning %q before the update: %s", tag, standingWarning,
			before.stdout+before.stderr)
	}
	result := h.pfm(home, "update", "--to", candidate, "--repo", h.repo)
	h.requireSuccess("update of a lived-in host from "+tag, result)
	h.requireVersion(home, candidate)
	// The gateway variable lives in the login shell alone: doctor names the
	// chats a schedule starts, which would start without it (#34). The Codex on
	// PATH is outside pfm's roster, so it has no crosschat, which crosschat names.
	h.requireInstalledDoctorWarnings(h.pfm(home, "doctor"), "doctor: engine-sync WARN "+standingWarning,
		"host-check: WARN shell-claude-env ",
		"doctor: crosschat WARN plugin.codex: codex does not have the crosschat plugin on")
	if _, err := os.Lstat(filepath.Join(home, e2eCodexHooks)); err == nil {
		t.Fatalf("update wrote %s on a host whose codex.homes is empty", e2eCodexHooks)
	}
}

// TestUpdateOfACheckoutHostE2E lets the last release carrying auto-effort, the
// plugin since renamed thinking-harder, update a host that
// installs its plugins from the clone's submodules, all initialised. The update
// brings submodules nobody initialised and checks out crosschat alone, which every
// chat verb runs on; where one replaces a renamed plugin the host runs, the update still lands, that plugin stays enabled, and doctor names
// the command that finishes the move.
func TestUpdateOfACheckoutHostE2E(t *testing.T) {
	t.Parallel()
	requireE2EFence(t)
	holdUpgradeSlot(t)
	tags := releaseTagsNewestFirst(t)
	// Pinned: every later release already has the renamed submodule.
	const tag = "v0.103.0"
	candidate := upgradeCandidateTag(t, tags)
	h, home := installShapedBase(t, tag, tag, candidate, nil, func(h *e2eHarness, home string) {
		initSubmodules(t, h.repo)
		config := h.readJSON(filepath.Join(home, "pfm.config.json"))
		claude, _ := config["claude"].(map[string]any)
		if claude == nil {
			claude = map[string]any{}
		}
		claude["pluginSource"] = "checkout"
		claude["plugins"] = []any{"auto-effort", "god-speed"}
		config["claude"] = claude
		h.writeJSON(filepath.Join(home, "pfm.config.json"), config)
	})
	// The update itself checks the chat engine's submodule out: from its local origin, the fence being offline.
	const chatEngine = "plugins/crosschat"
	runGitFixture(t, h.repo, "config", "submodule.crosschat.url", submoduleOrigin(h.repo, chatEngine))
	h.extraEnv = map[string]string{"GIT_ALLOW_PROTOCOL": "file"}
	result := h.pfm(home, "update", "--to", candidate, "--repo", h.repo)
	h.requireSuccess("update of a checkout host from "+tag, result)
	h.requireVersion(home, candidate)
	doctor := h.pfm(home, "doctor")
	waiting := "doctor: claude_plugins plugin thinking-harder is not installed with claude.pluginSource checkout: submodule " +
		"plugins/thinking-harder is not initialised in " + h.repo + ": run git submodule update --init " +
		"plugins/thinking-harder there — check the plugin out where named, or set claude.pluginCheckoutRoot, then run " +
		"pfm install --yes"
	if !slices.Contains(strings.Split(doctor.stdout, "\n"), waiting) {
		t.Fatalf("doctor of the updated checkout host lacks %q: %s", waiting, doctor.stdout)
	}
	requireEnabled := func(phase string, want map[string]any) {
		t.Helper()
		enabled, _ := h.readJSON(filepath.Join(home, ".claude", "settings.json"))["enabledPlugins"].(map[string]any)
		for _, id := range []string{"auto-effort@professor", "thinking-harder@professor"} {
			if enabled[id] != want[id] {
				t.Fatalf("%s: enabledPlugins[%s] = %v, want %v", phase, id, enabled[id], want[id])
			}
		}
	}
	requireEnabled("updated", map[string]any{"auto-effort@professor": true})
	h.updatesPastRetiredCheckouts(home, tag, candidate)
	initSubmodules(t, h.repo)
	h.requireSuccess("install once the submodules are initialised", h.pfm(home, "install", "--yes"))
	requireEnabled("submodules initialised", map[string]any{"thinking-harder@professor": true})
	settled := h.pfm(home, "doctor").stdout
	if !slices.Contains(strings.Split(settled, "\n"), "doctor: claude_plugins ok") {
		t.Fatalf("doctor once the submodules are initialised: %s", settled)
	}
}

// releasedHerdrClaudeFail starts the row a release before Herdr's own Claude
// integration became required prints for it: on a Herdr host the candidate
// installs that hook, state a released doctor fails and its updater cannot know.
const releasedHerdrClaudeFail = "doctor: herdr-integration: FAIL need=no bundled claude integration "

// injectedDoctorFail is the row failingDoctorSource's doctor prints.
const injectedDoctorFail = "e2e candidate FAIL injected"

// failsOnlyOn reports whether every FAIL row of a doctor's output starts with
// row, at least one doing so. In an update's output only the rows after the
// candidate's injected failure count: the rolled-back release's doctor.
func failsOnlyOn(output, row string) bool {
	if at := strings.LastIndex(output, injectedDoctorFail); at >= 0 {
		output = output[at+len(injectedDoctorFail):]
	}
	matched := false
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(line, " FAIL ") {
			continue
		}
		if !strings.HasPrefix(line, row) {
			return false
		}
		matched = true
	}
	return matched
}

// updateRollsBack runs `pfm update --to candidate`, which must fail on the
// candidate's injected doctor failure and roll back to base: the binary, its
// version and the source revision restored, no residue claimed beyond the
// released doctor's FAIL rows starting with a tolerated row. It returns the
// paths of the host that differ from before the update.
func (h *e2eHarness) updateRollsBack(home, base, candidate string, tolerated ...string) []string {
	h.t.Helper()
	before, err := h.snapshot(home)
	if err != nil {
		h.t.Fatalf("snapshot %s install: %v", base, err)
	}
	head := runGit(h.repo, "rev-parse", "HEAD")
	if head.err != nil {
		h.t.Fatalf("read source revision before update: %v: %s", head.err, head.stderr)
	}
	result := h.pfm(home, "update", "--to", candidate, "--repo", h.repo)
	output := result.stdout + result.stderr
	if result.err == nil {
		h.t.Fatalf("update to a candidate whose doctor fails succeeded, want a rollback; output=%q", output)
	}
	if !strings.Contains(output, injectedDoctorFail) ||
		!strings.Contains(output, "rolled back source to") {
		h.t.Fatalf("update did not roll back on the candidate's failed doctor; output=%q", output)
	}
	if strings.Contains(output, "rollback residue") {
		if len(tolerated) == 0 || !failsOnlyOn(output, tolerated[0]) {
			h.t.Fatalf("rollback to %s claimed residue; output=%q", base, output)
		}
		h.t.Logf("rollback to %s claimed residue on state it cannot know: %s", base, tolerated[0])
	}
	h.requireVersion(home, base)
	if after := runGit(h.repo, "rev-parse", "HEAD"); after.err != nil || after.stdout != head.stdout {
		h.t.Fatalf("source revision after rollback=%q err=%v, want %q", after.stdout, after.err, head.stdout)
	}
	after, err := h.snapshot(home)
	if err != nil {
		h.t.Fatalf("snapshot rolled-back host: %v", err)
	}
	emptyHash := sha256.Sum256(nil)
	before[e2eManagedRoot+"/update.lock"] = "file:" + hex.EncodeToString(emptyHash[:])
	differences, err := snapshotDifferences(before, after)
	if err != nil {
		h.t.Fatal(err)
	}
	return differences
}

func (h *e2eHarness) requireVersion(home, tag string) {
	h.t.Helper()
	version := h.pfm(home, "version")
	h.requireSuccess("pfm version", version)
	if got := strings.TrimSpace(version.stdout); got != "pfm "+tag {
		h.t.Fatalf("installed pfm version=%q, want pfm %s", got, tag)
	}
}

// installBase stages a source repository holding base (a release tag, or ""
// for the tree under test) tagged baseTag, then the candidate; builds base's
// own pfm, stamped baseTag, and installs it into a new home from that
// repository, as a host that built it from source.
func installBase(t *testing.T, base, baseTag, candidate string, inject map[string]string) (*e2eHarness, string) {
	t.Helper()
	return installShapedBase(t, base, baseTag, candidate, inject, nil)
}

// installShapedBase is installBase on a home shape reworks before the install.
func installShapedBase(
	t *testing.T,
	base, baseTag, candidate string,
	inject map[string]string,
	shape func(h *e2eHarness, home string),
) (*e2eHarness, string) {
	t.Helper()
	fixture := stageUpgradeRepo(t, base, baseTag, candidate, inject)
	binary := baseBinary(t, fixture, base, baseTag)
	h := &e2eHarness{
		t:          t,
		repo:       fixture,
		goCache:    requiredGoEnv(t, "GOCACHE"),
		goModCache: requiredGoEnv(t, "GOMODCACHE"),
		// Releases differ in the drop-in they write, so hosts side by side must
		// not share the machine's; the default directory is the install e2e's.
		ownManagedSettings: true,
	}
	home := h.newHome(binary)
	if shape != nil {
		shape(h, home)
	}
	install := []string{"install", "--yes"}
	// Releases before v0.83.0 provision the harvest sidecar at install unless skipped.
	if semver.Compare(baseTag, "v0.83.0") < 0 {
		install = append(install, "--skip-harvest")
	}
	h.requireSuccess("install "+baseTag, h.pfm(home, install...))
	return h, home
}

// stageUpgradeRepo makes a repository whose first commit is base's tree (a
// release tag's own, or the tree under test for ""), tagged baseTag, and
// whose second is the tree under test plus inject's files, tagged candidate.
// HEAD is left on baseTag, origin is the repository itself, so
// `pfm update --to candidate` fetches and fast-forwards.
func stageUpgradeRepo(t *testing.T, base, baseTag, candidate string, inject map[string]string) string {
	t.Helper()
	root, workTree, gitDir := sourceRepoRoot(t)
	fixture := filepath.Join(t.TempDir(), "source")
	if base == "" {
		if err := copySourceTreeWithGit(root, fixture, workTree, gitDir); err != nil {
			t.Fatalf("stage the tree under test as %s: %v", baseTag, err)
		}
	} else {
		stageReleaseTree(t, root, gitDir, base, fixture)
	}
	git := func(args ...string) {
		t.Helper()
		runGitFixture(t, fixture, args...)
	}
	commit := func(message, tag string) {
		t.Helper()
		stageFixtureSkill(t, fixture)
		git("add", "-A")
		stageGitlinks(t, fixture, tag)
		git("add", "-f", filepath.ToSlash(e2eFixtureSkill))
		git("commit", "-qm", message)
		git("tag", tag)
	}
	git("init", "-q")
	if err := cheapGitObjects(fixture); err != nil {
		t.Fatal(err)
	}
	if err := borrowGitObjects(fixture, sharedSourceRepo(t)); err != nil {
		t.Fatal(err)
	}
	git("config", "user.email", "fixture.invalid")
	git("config", "user.name", "fixture-identity")
	git("config", "core.hooksPath", ".githooks")
	commit("fixture base "+baseTag, baseTag)

	if base != "" {
		entries, err := os.ReadDir(fixture)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.Name() != ".git" {
				if err := os.RemoveAll(filepath.Join(fixture, entry.Name())); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := copySourceTreeWithGit(root, fixture, workTree, gitDir); err != nil {
			t.Fatalf("stage the tree under test over %s: %v", baseTag, err)
		}
	}
	for relative, body := range inject {
		target := filepath.Join(fixture, filepath.FromSlash(relative))
		if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
			t.Fatalf("inject %s into the candidate: %v", relative, err)
		}
	}
	commit("fixture candidate "+candidate, candidate)
	git("reset", "--hard", "-q", baseTag)
	git("remote", "add", "origin", fixture)
	return fixture
}

// stageReleaseTree extracts release's own tree from the source repository
// into fixture.
func stageReleaseTree(t *testing.T, root, gitDir, release, fixture string) {
	t.Helper()
	if err := os.MkdirAll(fixture, 0o700); err != nil {
		t.Fatal(err)
	}
	// The archive is piped into tar: a file between them writes the tree twice.
	args := append(sourceGitArgs(gitDir), "archive", release)
	archive := exec.Command("git", append(args, leftOutOfFixtures...)...)
	archive.Dir = root
	archive.Env = appendCleanEnv(os.Environ(), map[string]string{"GIT_CONFIG_NOSYSTEM": "1"})
	extract := exec.Command("tar", "-xf", "-", "-C", fixture)
	var archiveStderr, extractStderr bytes.Buffer
	archive.Stderr, extract.Stderr = &archiveStderr, &extractStderr
	stream, err := archive.StdoutPipe()
	if err != nil {
		t.Fatalf("pipe the %s archive: %v", release, err)
	}
	extract.Stdin = stream
	if err := archive.Start(); err != nil {
		t.Fatalf("archive release %s from %s: %v", release, root, err)
	}
	extractErr := extract.Run()
	// Closed before the wait: a tar that died early must not leave git blocked.
	closeErr := stream.Close()
	if err := archive.Wait(); err != nil {
		t.Fatalf("archive release %s from %s: %v: %s", release, root, err, strings.TrimSpace(archiveStderr.String()))
	}
	if extractErr != nil {
		t.Fatalf("extract release %s: %v: %s", release, extractErr, strings.TrimSpace(extractStderr.String()))
	}
	if closeErr != nil {
		t.Fatalf("close the %s archive pipe: %v", release, closeErr)
	}
}

func stageFixtureSkill(t *testing.T, fixture string) {
	t.Helper()
	target := filepath.Join(fixture, filepath.FromSlash(e2eFixtureSkill))
	if _, err := os.Stat(target); err == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatalf("stage e2e fixture skill directory: %v", err)
	}
	if err := os.WriteFile(target, []byte("# E2E fixture skill\n"), 0o600); err != nil {
		t.Fatalf("stage e2e fixture skill: %v", err)
	}
}

// sourceGitArgs addresses the source repository's own git metadata: the
// fence's explicit git dir, else discovery from the source root.
func sourceGitArgs(gitDir string) []string {
	args := []string{"-c", "safe.directory=*"}
	if gitDir != "" {
		args = append(args, "--git-dir="+gitDir)
	}
	return args
}

// releaseTagsNewestFirst lists the source repository's release tags, newest
// first; a repository with none (a shallow CI checkout) fails the test.
func releaseTagsNewestFirst(t *testing.T) []string {
	t.Helper()
	root, _, gitDir := sourceRepoRoot(t)
	result := runGit(root, append(sourceGitArgs(gitDir), "tag", "--list", "v*", "--sort=-v:refname")...)
	if result.err != nil {
		t.Fatalf("list release tags of %s: %v: %s", root, result.err, strings.TrimSpace(result.stderr))
	}
	var tags []string
	for _, tag := range strings.Fields(result.stdout) {
		if isReleaseTag(tag) {
			tags = append(tags, tag)
		}
	}
	if len(tags) == 0 {
		t.Fatalf("no release tag in %s: the release-upgrade e2e needs the repository's tags "+
			"(a CI checkout needs fetch-depth: 0)", root)
	}
	return tags
}

// releaseTagFor is env's tag when set, else tags[index].
func releaseTagFor(t *testing.T, tags []string, env string, index int) string {
	t.Helper()
	if explicit := strings.TrimSpace(os.Getenv(env)); explicit != "" {
		if !isReleaseTag(explicit) {
			t.Fatalf("invalid %s=%q: want semantic release tag", env, explicit)
		}
		return explicit
	}
	if index >= len(tags) {
		t.Fatalf("%s unset and the repository holds %d release tag(s), not the %d needed: %s",
			env, len(tags), index+1, strings.Join(tags, " "))
	}
	if semver.Compare(tags[index], e2eOldestUpdatable) < 0 {
		return e2eOldestUpdatable
	}
	return tags[index]
}

// upgradeCandidateTag is PFM_E2E_CURRENT_TAG when set, else the next minor
// release after the newest tag: the version the tree under test ships as.
func upgradeCandidateTag(t *testing.T, tags []string) string {
	t.Helper()
	if explicit := strings.TrimSpace(os.Getenv(e2eCurrentTag)); explicit != "" {
		if !isReleaseTag(explicit) {
			t.Fatalf("invalid %s=%q: want semantic release tag", e2eCurrentTag, explicit)
		}
		return explicit
	}
	parts := strings.Split(strings.TrimPrefix(tags[0], "v"), ".")
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		t.Fatalf("derive candidate tag from %s: %v", tags[0], err)
	}
	return fmt.Sprintf("v%s.%d.0", parts[0], minor+1)
}

// nextPatchTag is tag with its patch number raised by one.
func nextPatchTag(t *testing.T, tag string) string {
	t.Helper()
	parts := strings.Split(strings.TrimPrefix(tag, "v"), ".")
	patch, err := strconv.Atoi(parts[2])
	if err != nil {
		t.Fatalf("derive the next patch of %s: %v", tag, err)
	}
	return fmt.Sprintf("v%s.%s.%d", parts[0], parts[1], patch+1)
}

// canonicalPluginRecords re-hashes each Claude settings.json of snapshot, and
// the installed_plugins.json beside it, as canonical JSON without the plugin
// ids that settings.json disables. Install disables a retired plugin and never
// uninstalls it (the retired lists' claudePlugins), so a host updated from a
// release that installed one keeps it, disabled, by design; one still enabled
// stays a difference.
func canonicalPluginRecords(t *testing.T, home string, snapshot surfaceSnapshot) {
	t.Helper()
	for key, value := range snapshot {
		if path.Base(key) != "settings.json" || !strings.HasPrefix(value, "file:") {
			continue
		}
		settings := readFixtureJSON(t, home, key)
		enabled, _ := settings["enabledPlugins"].(map[string]any)
		var disabled []string
		for id, on := range enabled {
			if on == false {
				disabled = append(disabled, id)
				delete(enabled, id)
			}
		}
		snapshot[key] = canonicalJSONHash(t, home, settings)
		record := path.Join(path.Dir(key), "plugins", "installed_plugins.json")
		if !strings.HasPrefix(snapshot[record], "file:") {
			continue
		}
		installed := readFixtureJSON(t, home, record)
		plugins, _ := installed["plugins"].(map[string]any)
		for _, id := range disabled {
			delete(plugins, id)
		}
		snapshot[record] = canonicalJSONHash(t, home, installed)
	}
}

func readFixtureJSON(t *testing.T, home, relative string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(relative)))
	if err != nil {
		t.Fatalf("read %s: %v", relative, err)
	}
	document := map[string]any{}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("parse %s: %v", relative, err)
	}
	return document
}

func canonicalJSONHash(t *testing.T, home string, document map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal canonical JSON: %v", err)
	}
	sum := sha256.Sum256([]byte(normalizeHome(string(raw), home)))
	return "canonical:" + hex.EncodeToString(sum[:])
}

// differenceBodies shows each differing path's body in the expected home
// (none when "") and the actual one, so a red names what was left behind, not
// only where.
func differenceBodies(expectedHome, actualHome string, paths []string) string {
	var report strings.Builder
	for _, relative := range paths {
		for _, side := range []struct{ name, home string }{{"want", expectedHome}, {"got", actualHome}} {
			if side.home == "" {
				continue
			}
			target := filepath.Join(side.home, filepath.FromSlash(relative))
			if link, err := os.Readlink(target); err == nil {
				fmt.Fprintf(&report, "%s %s: link to %s\n", side.name, relative, normalizeHome(link, side.home))
				continue
			}
			body, err := os.ReadFile(target)
			if err != nil {
				fmt.Fprintf(&report, "%s %s: %v\n", side.name, relative, err)
				continue
			}
			fmt.Fprintf(&report, "%s %s:\n%s\n", side.name, relative, normalizeHome(string(body), side.home))
		}
	}
	return report.String()
}
