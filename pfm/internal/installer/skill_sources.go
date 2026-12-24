package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/globallink"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// skillSourcesRelative is the host-global registry of skills fetched from
// their own public repositories — pfm install is its one owner: it fetches
// each into the store (skillStoreRoot) and links it into {ConfigDir}/skills/
// (the store's, or the --config-dir dir) and into ~/.agents/skills/ (read by
// Codex and OpenCode).
const skillSourcesRelative = "templates/global/skills/sources.json"

const (
	// skillGitTimeout bounds every git call a skill fetch makes.
	skillGitTimeout = 60 * time.Second
	// skillSourceBudget bounds all git calls for one source together.
	skillSourceBudget = 120 * time.Second
	// skillGitWaitDelay bounds the wait, past skillGitTimeout, for a git
	// grandchild still holding the output pipes.
	skillGitWaitDelay = 2 * time.Second
)

var (
	skillSourceName       = lazyregexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	unresolvedPlaceholder = lazyregexp.MustCompile(`\{[A-Z][A-Z0-9_]*\}`)
)

type skillSourceRecord struct {
	Repo         string   `json:"repo"`
	Parameterize []string `json:"parameterize"`
}

// skillSource is one validated registry entry. Problem, when set, is the
// named skip line the entry reports instead of being fetched or linked.
type skillSource struct {
	Name    string
	Repo    string
	Problem string
}

func skillStoreRoot(home string) string {
	return filepath.Join(managedRootForHome(home), "skills")
}

// loadSkillSources reads {sourceRepo}/templates/global/skills/sources.json.
// present=false is an absent file; a read, placeholder or registry decode
// failure is an error naming the path, never an empty registry. A record that
// does not decode is its entry's Problem; an unknown key or an owner fallback is a note.
func loadSkillSources(sourceRepo, releaseURL string) (sources []skillSource, present bool, notes []string, err error) {
	path := filepath.Join(sourceRepo, filepath.FromSlash(skillSourcesRelative))
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil, nil
	}
	if err != nil {
		return nil, false, nil, fmt.Errorf("read %s: %w", path, err)
	}
	content, ownerNote, err := resolveOwnerPlaceholder(content, sourceRepo, releaseURL)
	if err != nil {
		return nil, false, nil, fmt.Errorf("%s: %w", path, err)
	}
	if ownerNote != "" {
		notes = append(notes, ownerNote)
	}
	var registry map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(content))
	if err := decoder.Decode(&registry); err != nil {
		return nil, false, nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, false, nil, fmt.Errorf("decode %s: trailing content after the registry object", path)
	}
	var records map[string]json.RawMessage
	if err := json.Unmarshal(registry["source_fetched"], &records); err != nil || records == nil {
		return nil, false, nil, fmt.Errorf("decode %s: no source_fetched object", path)
	}
	for key := range registry {
		if key != "_comment" && key != "source_fetched" {
			notes = append(notes, "SKILL-SOURCES-UNKNOWN-KEY "+key+" in "+path+": ignored")
		}
	}
	sort.Strings(notes)
	templates := filepath.Join(sourceRepo, "templates", "global", "skills")
	sources = make([]skillSource, 0, len(records))
	for name, raw := range records {
		record, recordDecoder := skillSourceRecord{}, json.NewDecoder(bytes.NewReader(raw))
		recordDecoder.DisallowUnknownFields()
		decodeErr := recordDecoder.Decode(&record)
		source := skillSource{Name: name, Repo: strings.TrimSpace(record.Repo)}
		switch {
		case !skillSourceName.MatchString(name):
			source.Problem = "SKILL-SOURCE-INVALID " + name + ": name must be one segment matching " +
				skillSourceName.String()
		case decodeErr != nil:
			source.Problem = "SKILL-SOURCE-INVALID " + name + ": decode its record in " + path + ": " + decodeErr.Error()
		case source.Repo == "":
			source.Problem = "SKILL-SOURCE-INVALID " + name + ": repo is empty in " + path
		case unresolvedPlaceholder.MatchString(source.Repo):
			source.Problem = "SKILL-SOURCE-UNRESOLVED " + name + ": repo " + source.Repo +
				" carries unresolved placeholder " + unresolvedPlaceholder.FindString(source.Repo)
		case len(record.Parameterize) != 0:
			source.Problem = "SKILL-SOURCE-UNSUPPORTED " + name + ": parameterize " +
				strings.Join(record.Parameterize, ",") + " is not applied by pfm install"
		}
		if source.Problem == "" {
			clash := filepath.Join(templates, name)
			if info, statErr := os.Stat(clash); statErr == nil && info.IsDir() {
				source.Problem = "SKILL-SOURCE-CLASH " + name + ": " + clash +
					" ships a template skill of the same name; the template skill is linked"
			} else if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
				source.Problem = "SKILL-SOURCE-UNREADABLE " + name + ": inspect template skill " + clash + ": " + statErr.Error()
			}
		}
		sources = append(sources, source)
	}
	sort.Slice(sources, func(left, right int) bool { return sources[left].Name < sources[right].Name })
	return sources, true, notes, nil
}

// wireSourceFetchedSkills fetches registered skills into managed storage and links
// them into {ConfigDir}/skills and ~/.agents/skills (a withheld one into the latter alone).
func (installer *engine) wireSourceFetchedSkills(sourceRepo string) error {
	registry := filepath.Join(sourceRepo, filepath.FromSlash(skillSourcesRelative))
	sources, present, notes, err := loadSkillSources(sourceRepo, installer.options.ThemeReleaseURL)
	if err != nil {
		installer.skip("SKILL-SOURCES-FAILED " + err.Error())
		return nil
	}
	for _, note := range notes {
		installer.skip(note)
	}
	if !present {
		installer.skip("source-fetched skills registry absent at " + registry + " (0 entries)")
		return nil
	}
	storeRoot := skillStoreRoot(installer.options.Home)
	unlock, busy, err := installer.lockSkillStore(storeRoot)
	if err != nil {
		installer.skip("SKILL-SOURCES-FAILED " + err.Error())
		return nil
	}
	if busy {
		installer.skip(
			"SKILL-SOURCES-BUSY another pfm install holds " + storeRoot + "; source-fetched skills left as they are",
		)
		return nil
	}
	defer unlock()
	rootExists, err := checkSkillStoreRoot(storeRoot)
	if err != nil {
		installer.skip("SKILL-SOURCES-FAILED " + err.Error() + " (remove it, then run pfm install --yes)")
		return nil
	}
	installer.say("source-fetched skills -> %s", storeRoot)
	active := make(map[string]bool, len(sources))
	fetch := false
	for _, source := range sources {
		if !strings.HasPrefix(source.Problem, "SKILL-SOURCE-CLASH ") {
			active[source.Name] = true
		}
		fetch = fetch || source.Problem == ""
	}
	if !rootExists && fetch && !installer.options.SkillSourcesOffline {
		if err := installer.change("create "+storeRoot, func() error {
			return os.Mkdir(storeRoot, 0o755)
		}); err != nil {
			return err
		}
		rootExists = true
	}
	if err := installer.retireSkillSources(active); err != nil {
		return err
	}
	var failed error // one source's failure costs only that source's links
	for _, source := range sources {
		if source.Problem != "" {
			installer.skip(source.Problem)
			continue
		}
		store := filepath.Join(storeRoot, source.Name)
		linkable, err := installer.fetchSkillSource(source, store)
		if failed = errors.Join(failed, err); err != nil || !linkable {
			continue
		}
		failed = errors.Join(failed, installer.linkSourceFetchedSkill(source.Name, store, storeRoot))
	}
	if rootExists {
		dirs := installer.skillSourceLinkDirs()
		recorded, _, err := readSkillLinkLedger(installer.options.Home)
		if err != nil {
			return errors.Join(failed, err)
		}
		seen := map[string]bool{}
		for _, dir := range dirs {
			seen[paths.PhysicalPath(dir)] = true
		}
		for _, dir := range recorded {
			if !seen[paths.PhysicalPath(dir)] {
				dirs = append(dirs, dir)
				seen[paths.PhysicalPath(dir)] = true
			}
		}
		content, err := json.MarshalIndent(skillLinkLedger{Version: skillLinkLedgerVersion, LinkDirs: dirs}, "", "  ")
		if err != nil {
			return errors.Join(failed, fmt.Errorf("encode skill link ledger: %w", err))
		}
		content = append(content, '\n')
		ledger := skillLinkLedgerPath(installer.options.Home)
		current, readErr := os.ReadFile(ledger)
		if readErr != nil || !bytes.Equal(current, content) {
			if err := installer.change("record skill link dirs "+strings.Join(dirs, ", ")+" in "+ledger, func() error {
				return atomicfile.Write(ledger, content, 0o644)
			}); err != nil {
				return errors.Join(failed, err)
			}
		}
	}
	installer.say("")
	return failed
}

// checkSkillStoreRoot refuses a store root that exists as anything but a real
// directory: an operator's link there is never read or emptied through.
func checkSkillStoreRoot(storeRoot string) (exists bool, err error) {
	info, err := os.Lstat(storeRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect skill store root %s: %w", storeRoot, err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("refuse skill store root %s: not a real directory", storeRoot)
	}
	return true, nil
}

// lockSkillStore takes the skill store lock (apply only): a non-blocking
// exclusive flock on the store root's parent, the managed root, so the root's
// own creation happens under it. An absent parent is left unlocked: pfm has
// staged nothing there, and the root's os.Mkdir fails beneath it. busy=true
// means another install holds it; unlock releases it.
func (installer *engine) lockSkillStore(storeRoot string) (unlock func(), busy bool, err error) {
	if !installer.apply {
		return func() {}, false, nil
	}
	parent := filepath.Dir(storeRoot)
	root, err := os.Open(parent)
	if errors.Is(err, fs.ErrNotExist) {
		return func() {}, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("open skill store lock %s: %w", parent, err)
	}
	if err := syscall.Flock(int(root.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if closeErr := root.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("lock skill store %s: %w", parent, err)
	}
	return func() {
		// LOCK_UN releases the lock for every copy of the descriptor, including
		// one a concurrently forked child holds until it execs; Close alone does not.
		unlockErr := syscall.Flock(int(root.Fd()), syscall.LOCK_UN)
		if err := errors.Join(unlockErr, root.Close()); err != nil {
			installer.skip("unlock skill store " + parent + ": " + err.Error())
		}
	}, false, nil
}

func (installer *engine) skillSourceLinkTargets(name string) []string {
	targets := installer.skillSourceLinkDirs()
	for index, dir := range targets {
		targets[index] = filepath.Join(dir, name)
	}
	return targets
}

// wireSkillSourceLink is wireGlobalLink's idiom: a real entry at the target
// that globallink cannot prove a byte-equal copy of the store (a hand-copied
// skill, or a file under the skill's name) is the operator's — a reported
// conflict naming which it is, left untouched; a proven copy is replaced.
func (installer *engine) wireSkillSourceLink(store, target, storeRoot string) error {
	state, found, err := globallink.ClassifyLink(target, store, storeRoot, globallink.Dir)
	if err != nil {
		return fmt.Errorf("inspect skill link %s: %w", target, err)
	}
	switch state {
	case globallink.Correct:
		installer.ok(target)
		return nil
	case globallink.Conflict:
		if found == "" {
			info, err := os.Lstat(target)
			if err != nil {
				return fmt.Errorf("inspect skill link %s: %w", target, err)
			}
			entry := "a real file"
			if info.IsDir() {
				entry = "a real directory"
			}
			installer.skip(
				"CONFLICT " + target + ": " + entry + ", not ours; preserved (remove it to link -> " + store + ")",
			)
			return nil
		}
		installer.skip(globallink.DescribeState(state, target, store, found) + "; preserved")
		return nil
	}
	return installer.change(
		globallink.DescribeState(state, target, store, found),
		func() error {
			return globallink.Apply(target, store, state)
		},
	)
}

// fetchSkillSource brings the store to the registry repo's default-branch
// head without running git inside it. A fresh shallow clone is swapped into
// place and its sibling commit record rewritten. A dry run reads no remote.
// Each fetch failure reports the usable tree left at the store.
func (installer *engine) fetchSkillSource(source skillSource, store string) (linkable bool, err error) {
	info, err := os.Lstat(store)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		installer.skip("SKILL-FETCH-FAILED " + source.Name + ": inspect store: " + err.Error())
		return false, nil
	}
	if exists && !info.IsDir() {
		installer.skip("SKILL-FETCH-FAILED " + source.Name + ": store " + store +
			" is not a directory; preserved (remove it, then run pfm install --yes)")
		return false, nil
	}
	if installer.options.SkillSourcesOffline {
		state := "no store copy; nothing linked"
		if exists {
			state = "the store copy is still linked"
		}
		installer.skip(
			"SKILL-FETCH-SKIPPED " + source.Name + ": " + paths.EnvSkillSourcesOffline + "=1 (" + state + ")",
		)
		return installer.linkableStore(source.Name, store), nil
	}
	if !installer.apply {
		if exists {
			if err := checkSkillFile(store); err != nil {
				return true, installer.change("re-clone "+store+" from "+source.Repo+" ("+err.Error()+")", nil)
			}
			installer.say("check   %s against %s (a dry run reads no remote; the apply replaces it if the head moved)",
				store, source.Repo)
			return installer.linkableStore(source.Name, store), nil
		}
		return true, installer.change(
			"fetch "+source.Repo+" -> "+store,
			func() error { return nil },
		)
	}
	deadline := installer.now().Add(clock.Bound(skillSourceBudget))
	keeping := ""
	if exists {
		keeping = " (keeping " + store + ")"
	}
	fail := func(reason string) (bool, error) {
		installer.skip("SKILL-FETCH-FAILED " + source.Name + ": " + reason + keeping)
		return installer.linkableStore(source.Name, store), nil
	}
	head, err := installer.runSkillGit(deadline, "ls-remote", "--", source.Repo, "HEAD")
	commit, _, _ := strings.Cut(head, "\t")
	if err == nil && commit == "" {
		err = fmt.Errorf("git ls-remote %s: no HEAD", source.Repo)
	}
	if err != nil {
		return fail(err.Error())
	}
	record := skillCommitPath(store)
	recorded, err := os.ReadFile(record)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		installer.skip("unreadable skill commit record " + record + ": " + err.Error() + "; re-cloning " + source.Name)
	}
	was := strings.TrimSpace(string(recorded))
	if was == commit && checkSkillFile(store) == nil {
		installer.ok(store + " at " + shortCommit(commit))
		return true, nil
	}
	staging, err := os.MkdirTemp(filepath.Dir(store), "."+source.Name+".fetch-")
	if err != nil {
		return fail("create a staging directory: " + err.Error())
	}
	trash := staging + ".old"
	defer func() {
		if removeErr := os.RemoveAll(staging); removeErr != nil {
			installer.skip("leave skill staging directory " + staging + ": " + removeErr.Error())
		}
	}()
	if _, err := installer.runSkillGit(
		deadline,
		"clone",
		"--depth",
		"1",
		"--quiet",
		"--",
		source.Repo,
		staging,
	); err != nil {
		return fail(err.Error())
	}
	if err := checkSkillFile(staging); errors.Is(err, fs.ErrNotExist) {
		installer.skip(
			"SKILL-SOURCE-MISSING " + source.Name + " (" + source.Repo + " has no root SKILL.md" + keeping + ")",
		)
		return installer.linkableStore(source.Name, store), nil
	} else if err != nil {
		return fail(source.Repo + ": " + err.Error())
	}
	cloned, err := installer.runSkillGit(deadline, "--git-dir", filepath.Join(staging, ".git"), "rev-parse", "HEAD")
	if err != nil {
		return fail(err.Error())
	}
	clone, err := os.Stat(staging)
	if err != nil {
		return fail("inspect the fresh clone: " + err.Error())
	}
	message := "fetch " + source.Repo + " -> " + store
	if exists {
		if was == "" {
			was = "unrecorded"
		}
		message = "update " + store + " " + shortCommit(was) + " -> " + shortCommit(cloned) + " from " + source.Repo
	}
	err = installer.change(message, func() error {
		if err := swapSkillStore(staging, trash, store, exists); err != nil {
			return err
		}
		return atomicfile.Write(record, []byte(cloned+"\n"), 0o644)
	})
	current, statErr := os.Lstat(store)
	if err != nil && exists && statErr != nil {
		return false, fmt.Errorf("replace skill store %s: %w (the old copy is kept at %s)", store, err, trash)
	}
	if removeErr := os.RemoveAll(trash); removeErr != nil {
		installer.skip("leave the old skill store copy " + trash + ": " + removeErr.Error())
	}
	if err != nil && statErr == nil && os.SameFile(current, clone) {
		installer.skip("SKILL-FETCH-FAILED " + source.Name + ": " + err.Error() + " (" + store +
			" holds the new clone at " + shortCommit(cloned) + ")")
		return installer.linkableStore(source.Name, store), nil
	}
	if err != nil {
		return fail(err.Error())
	}
	return true, nil
}

var skillStoreRename = os.Rename

// swapSkillStore moves the old store aside to trash and the fresh clone into
// place; a failed move puts the old store back. The caller removes trash
// unless the restore failed.
func swapSkillStore(staging, trash, store string, exists bool) error {
	if !exists {
		return skillStoreRename(staging, store)
	}
	if err := skillStoreRename(store, trash); err != nil {
		return fmt.Errorf("move %s aside: %w", store, err)
	}
	if err := skillStoreRename(staging, store); err != nil {
		if restoreErr := skillStoreRename(trash, store); restoreErr != nil {
			return errors.Join(fmt.Errorf("move %s into place: %w", staging, err),
				fmt.Errorf("restore %s from %s: %w", store, trash, restoreErr))
		}
		return fmt.Errorf("move %s into place (old store restored): %w", staging, err)
	}
	return nil
}

// skillCommitPath is the pfm-owned record of the commit store was cloned at:
// a sibling in the store root, where no fetched tree reaches.
func skillCommitPath(store string) string {
	return filepath.Join(filepath.Dir(store), "."+filepath.Base(store)+".commit")
}

// errSkillFileUnusable marks a root SKILL.md that exists but is no regular file
// inside its tree.
var errSkillFileUnusable = errors.New("not a regular file inside its skill tree")

// checkSkillFile is the one inspection pfm makes of a fetched tree: dir's root
// SKILL.md must be a regular file, or a link resolving to one inside dir. Its
// three failures read apart: absent wraps fs.ErrNotExist; a directory, a
// dangling or looping link or a link out of dir wraps errSkillFileUnusable;
// any other error is a path pfm could not inspect.
func checkSkillFile(dir string) error {
	path := filepath.Join(dir, "SKILL.md")
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect %s: %w", path, err)
	}
	if info.Mode().Type() == fs.ModeSymlink {
		root, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return fmt.Errorf("inspect %s: %w", dir, err)
		}
		target, err := filepath.EvalSymlinks(path)
		var errno syscall.Errno
		if err != nil && errors.As(err, &errno) && errno != syscall.ENOENT && errno != syscall.ENOTDIR {
			return fmt.Errorf("inspect %s: %w", path, err)
		} else if err != nil {
			return fmt.Errorf("%s: %v: %w", path, err, errSkillFileUnusable)
		}
		if !withinGlobalSource(target, root) {
			return fmt.Errorf("%s -> %s leaves %s: %w", path, target, root, errSkillFileUnusable)
		}
		if info, err = os.Lstat(target); err != nil {
			return fmt.Errorf("inspect %s: %w", target, err)
		}
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s (mode %s): %w", path, info.Mode().Type(), errSkillFileUnusable)
	}
	return nil
}

// linkableStore reports whether store holds a usable root SKILL.md; an
// existing store without one is one named skip telling absent
// (SKILL-SOURCE-MISSING), unusable (SKILL-SOURCE-INVALID) and uninspectable
// (SKILL-FETCH-FAILED) apart.
func (installer *engine) linkableStore(name, store string) bool {
	err := checkSkillFile(store)
	if err == nil {
		return true
	}
	if _, storeErr := os.Lstat(store); storeErr != nil {
		return false
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		installer.skip("SKILL-SOURCE-MISSING " + name + " (" + err.Error() + ")")
	case errors.Is(err, errSkillFileUnusable):
		installer.skip("SKILL-SOURCE-INVALID " + name + ": " + err.Error())
	default:
		installer.skip("SKILL-FETCH-FAILED " + name + ": inspect store: " + err.Error())
	}
	return false
}

// runSkillGit runs one git call outside every repository — its working
// directory is the store root's parent, and runSkillGitContext stops discovery
// there — under both skillGitTimeout and the source's deadline, returning
// trimmed stdout.
func (installer *engine) runSkillGit(deadline time.Time, args ...string) (string, error) {
	remaining := deadline.Sub(installer.now())
	if remaining <= 0 {
		return "", fmt.Errorf(
			"skill fetch budget of %s spent before git %s",
			skillSourceBudget,
			strings.Join(args, " "),
		)
	}
	git, err := installer.processRunner().LookPath("git")
	if err != nil {
		return "", fmt.Errorf("resolve git: %w", err)
	}
	dir := filepath.Dir(skillStoreRoot(installer.options.Home))
	timeout := min(clock.Bound(skillGitTimeout), deadline.Sub(installer.now()))
	callDeadline := installer.now().Add(clock.Bound(skillGitTimeout))
	if deadline.Before(callDeadline) {
		callDeadline = deadline
	}
	ctx, cancel := context.WithDeadline(context.Background(), callDeadline)
	defer cancel()
	return runSkillGitContext(ctx, installer.processRunner(), timeout, skillGitWaitDelay, git, dir, args...)
}

// runSkillGitWith runs git in dir without the inherited variables that select
// a repository (deps.WithoutGitRepoVars), with discovery stopped above dir
// (GIT_CEILING_DIRECTORIES) and credential prompts disabled — the overrides
// appended last, so each wins over an inherited value. WaitDelay bounds the
// wait for a grandchild (git-remote-https) still holding the output pipes
// after the timeout kills git; every failure carries git's stderr tail.
func runSkillGitWith(
	runner deps.Runner,
	timeout, waitDelay time.Duration,
	git, dir string,
	args ...string,
) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clock.Bound(timeout))
	defer cancel()
	return runSkillGitContext(ctx, runner, timeout, waitDelay, git, dir, args...)
}

func runSkillGitContext(
	ctx context.Context, runner deps.Runner, timeout, waitDelay time.Duration, git, dir string, args ...string,
) (string, error) {
	env := make([]string, 0, len(os.Environ())+4)
	sshConfigured := false
	sshCommand := ""
	for _, entry := range deps.WithoutGitRepoVars(os.Environ()) {
		name, value, _ := strings.Cut(entry, "=")
		if name == "GIT_SSH_COMMAND" {
			sshCommand = value
		}
		sshConfigured = sshConfigured || name == "GIT_SSH_COMMAND" || name == "GIT_SSH"
		env = append(env, entry)
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS=",
		"GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
	if sshConfigured && skillGitUsesSSH(args) && !skillSSHCommandNoninteractive(sshCommand) {
		return "", fmt.Errorf(
			"source-fetched skills require a noninteractive SSH command; set GIT_SSH_COMMAND with -o BatchMode=yes (custom GIT_SSH alone cannot prove noninteractive behavior)",
		)
	}
	if !sshConfigured || (skillGitRemoteOperation(args) && !skillGitUsesSSH(args)) {
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	if skillGitRemoteOperation(args) {
		env = append(env, "GIT_SSH_VARIANT=ssh")
	}
	result, err := runner.Run(ctx, append([]string{git}, args...), deps.RunOptions{
		Dir: dir, Env: env, WaitDelay: waitDelay,
	})
	tail := strings.TrimSpace(string(result.Stderr))
	if lines := strings.Split(tail, "\n"); len(lines) > 3 {
		tail = strings.Join(lines[len(lines)-3:], "\n")
	}
	command := "git " + strings.Join(args, " ")
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "", fmt.Errorf("%s timed out after %s: %s", command, timeout, tail)
	case err != nil:
		return "", fmt.Errorf("%s: %w: %s", command, err, tail)
	case result.ExitCode != 0:
		return "", fmt.Errorf("%s: exit %d: %s", command, result.ExitCode, tail)
	}
	return strings.TrimSpace(string(result.Stdout)), nil
}

func shortCommit(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// skillSourceLinkDirs names {ConfigDir}/skills (the store's, or the
// --config-dir dir) and ~/.agents/skills.
func (installer *engine) skillSourceLinkDirs() []string {
	return []string{filepath.Join(installer.options.ConfigDir, "skills"), agentsSkillDir(installer.options.Home)}
}

// retireSkillSources removes every link resolving into the skill store whose
// store name is not in active, then every store entry not in active (a
// leftover staging directory included), keeping an active store's commit
// record. Uninstall passes an empty set.
func (installer *engine) retireSkillSources(active map[string]bool) error {
	storeRoot := skillStoreRoot(installer.options.Home)
	recorded, _, ledgerErr := readSkillLinkLedger(installer.options.Home)
	if ledgerErr != nil {
		return ledgerErr
	}
	dirs := append(installer.skillSourceLinkDirs(), recorded...)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect skill registry %s: %w", dir, err)
		}
		for _, entry := range entries {
			path := filepath.Join(dir, entry.Name())
			target, linked := resolvedLink(path)
			if !linked || !withinGlobalSource(target, storeRoot) || target == storeRoot {
				continue
			}
			relative, err := filepath.Rel(storeRoot, target)
			if err != nil {
				return fmt.Errorf("resolve skill link %s -> %s: %w", path, target, err)
			}
			name := strings.SplitN(relative, string(filepath.Separator), 2)[0]
			reason, err := installer.sourceSkillLinkRetirement(dir, name, active)
			if err != nil {
				return fmt.Errorf("skill link %s: plugin state unknown: %w", path, err)
			}
			if reason == "" {
				continue
			}
			if err := installer.retire(path, reason); err != nil {
				return err
			}
		}
	}
	entries, err := os.ReadDir(storeRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect skill store %s: %w", storeRoot, err)
	}
	kept := make(map[string]bool, 2*len(active))
	for name := range active {
		kept[name] = true
		store := filepath.Join(storeRoot, name)
		kept[filepath.Base(skillCommitPath(store))] = true
		if _, err := os.Lstat(store); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		trash := ""
		for _, entry := range entries {
			if entry.IsDir() && strings.HasPrefix(entry.Name(), "."+name+".fetch-") &&
				strings.HasSuffix(entry.Name(), ".old") {
				trash = filepath.Join(storeRoot, entry.Name())
			}
		}
		if trash == "" {
			continue
		}
		if err := installer.change("restore "+store+" from "+trash+" (an interrupted swap)", func() error {
			if err := skillStoreRename(trash, store); err != nil {
				return fmt.Errorf("restore %s from %s: %w", store, trash, err)
			}
			return nil
		}); err != nil {
			return err
		}
		kept[filepath.Base(trash)] = true
	}
	for _, entry := range entries {
		if kept[entry.Name()] {
			continue
		}
		path := filepath.Join(storeRoot, entry.Name())
		installer.markRemoved(path)
		if err := installer.change(
			"retire "+path+" (unregistered source-fetched skill store)",
			func() error { return os.RemoveAll(path) },
		); err != nil {
			return err
		}
	}
	return nil
}

// unwireSkillSources is uninstall's half: every store link, the stores and
// their commit records. A store root that is not a real directory, or is held
// by an install, is a named skip, and the rest of the uninstall runs on.
func (installer *engine) unwireSkillSources() error {
	storeRoot := skillStoreRoot(installer.options.Home)
	unlock, busy, err := installer.lockSkillStore(storeRoot)
	if err != nil {
		installer.skip("SKILL-SOURCES-FAILED " + err.Error() + "; source-fetched skills left (rerun pfm uninstall)")
		return nil
	}
	if busy {
		installer.skip("SKILL-SOURCES-BUSY another pfm install holds " + storeRoot +
			"; source-fetched skills left (rerun pfm uninstall once it ends)")
		return nil
	}
	defer unlock()
	if _, err := checkSkillStoreRoot(storeRoot); err != nil {
		installer.skip("SKILL-SOURCES-FAILED " + err.Error() + " (remove it, then rerun pfm uninstall)")
		return nil
	}
	if err := installer.retireSkillSources(map[string]bool{}); err != nil {
		return err
	}
	ledger := skillLinkLedgerPath(installer.options.Home)
	if _, err := os.Lstat(ledger); err == nil {
		if err := installer.change("retire "+ledger+" (source-fetched skill link record)", func() error {
			return os.Remove(ledger)
		}); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect skill link ledger %s: %w", ledger, err)
	}
	return installer.retireEmptyDir(storeRoot)
}
