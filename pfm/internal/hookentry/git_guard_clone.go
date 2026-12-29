package hookentry

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

const (
	gitGuardVerbClone   = "clone"
	gitGuardCloneWayOut = "Clone into a new folder outside every git repository (the scratch or temp directory)," +
		" with the URL and the folder written literally and no other option:" +
		" `git clone --depth 1 <url> <temp directory>/<folder>`."
)

// git clone's options that neither run code nor write outside the new folder.
// The list is an allowlist in full spellings, since git accepts any unique
// prefix of a long option: what it does not name is refused.
var (
	// gitGuardCloneShorts are the short letters taking no value, and
	// gitGuardCloneShortValued those taking one, attached or next.
	gitGuardCloneShorts      = "qvnsl46"
	gitGuardCloneShortValued = "obj"
	gitGuardCloneFlags       = strings.Fields("--quiet --verbose --progress --no-checkout --bare --mirror --local" +
		" --no-local --no-hardlinks --shared --dissociate --single-branch --no-single-branch --tags --no-tags" +
		" --sparse --shallow-submodules --no-shallow-submodules --remote-submodules --no-remote-submodules" +
		" --also-filter-submodules --reject-shallow --no-reject-shallow --ipv4 --ipv6 --recurse-submodules" +
		" --no-recurse-submodules --recursive")
	gitGuardCloneValued = strings.Fields("--depth --branch --origin --jobs --filter --shallow-since" +
		" --shallow-exclude --reference --reference-if-able --revision --ref-format --server-option")
	// gitGuardCloneGlobals are git's own options allowed before clone, -C apart.
	gitGuardCloneGlobals = []string{"--no-pager", "-P", "--no-replace-objects", "--no-optional-locks"}
	// gitGuardCloneEnv are the GIT_ variables that change no code and no path.
	gitGuardCloneEnv     = []string{"GIT_TERMINAL_PROMPT", "GIT_LFS_SKIP_SMUDGE"}
	gitGuardCloneSchemes = []string{"http", "https", "ssh", "git", "file", "ftp", "ftps", "git+ssh", "ssh+git"}
)

var (
	// gitGuardCloneHelper is `<helper>::address`, git's remote-helper form.
	gitGuardCloneHelper = lazyregexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+.-]*::`)
	// gitGuardCloneFed is a wrapper that adds words to git's, or runs it in
	// each found file's directory; cmdparse unwraps both without a trace.
	gitGuardCloneFed = lazyregexp.MustCompile(`(?:\bxargs|\s-(?:execdir|okdir))\b[^;&|\n]*\bgit\b`)
	// gitGuardCloneMoved is a wrapper that changes the directory git runs in.
	gitGuardCloneMoved = lazyregexp.MustCompile(`\b(?:env|sudo)\b[^;&|\n]*\s(?:-[A-Za-z]*[CDR]|--chdir|--chroot)`)
)

// cloneRefusal is why `git clone` may not run, "" when it may: every caller's,
// into a folder outside every git repository. globals are git's words before
// `clone` and rest those after it; dir and lost are gitGuardPart's.
func (caller *gitGuardCaller) cloneRefusal(part *cmdparse.Part, globals, rest []string, dir, lost string) string {
	for name := range part.Env {
		moved := name == guardHomeEnv || name == "XDG_CONFIG_HOME"
		if moved || (strings.HasPrefix(name, "GIT_") && !slices.Contains(gitGuardCloneEnv, name)) {
			return "`" + name + "`, set for it, can run code or write outside the new folder"
		}
	}
	if gitGuardCloneFed.MatchString(caller.command) {
		return "`xargs` or `find -execdir` changes what it clones or where"
	}
	// base is the directory a relative destination starts from, "" when unread.
	base := dir
	if lost != "" || gitGuardCloneMoved.MatchString(caller.command) {
		base = ""
	}
	for i := 0; i < len(globals)-1; i++ { // the last word of globals is `clone`
		switch word := globals[i]; {
		case word == "-C":
			i++
			switch to, read := caller.cloneHome(globals[i]); {
			case !read || gitGuardCloneUnread(to):
				base = ""
			case filepath.IsAbs(to):
				base = to
			case base != "":
				base += "/" + to
			}
		case !slices.Contains(gitGuardCloneGlobals, word):
			return gitGuardCloneOption(word)
		}
	}
	operands, bare, refused := gitGuardCloneWords(rest)
	if refused != "" {
		return gitGuardCloneOption(refused)
	}
	if len(operands) == 0 {
		return "it names no repository"
	}
	if len(operands) > 2 {
		return "it names more than a repository and a destination"
	}
	source := operands[0]
	// The part of a source that picks its transport must be read.
	head, _, scp := strings.Cut(source, ":")
	if !scp || strings.Contains(head, "/") {
		head, _, _ = strings.Cut(source, "/")
	}
	if strings.ContainsAny(head, "$`") {
		return "its source `" + source + "` cannot be read from the command"
	}
	scheme, _, url := strings.Cut(source, "://")
	if gitGuardCloneHelper.MatchString(source) || (url && !slices.Contains(gitGuardCloneSchemes, scheme)) {
		return "its source `" + source + "` runs a command instead of fetching"
	}
	if len(operands) > 1 {
		return caller.cloneDestination(operands[1], base)
	}
	return caller.cloneDestination(gitGuardCloneName(source, bare), base)
}

// cloneDestination refuses a destination that cannot be read, or that lies in
// a git repository once its symlinks resolve.
func (caller *gitGuardCaller) cloneDestination(dest, base string) string {
	unread := "its destination `" + dest + "` cannot be read from the command"
	if dest == "" || dest == "." || dest == ".." || gitGuardCloneUnread(dest) {
		return unread
	}
	path, read := caller.cloneHome(dest)
	if !read {
		return unread
	}
	if !filepath.IsAbs(path) {
		if !filepath.IsAbs(base) {
			return unread
		}
		path = base + "/" + path
	}
	physical, ok := gitGuardPhysical(path)
	if !ok {
		return unread
	}
	if repo := gitGuardRepository(physical); repo != "" {
		return "its destination " + physical + " lies inside the git repository " + repo
	}
	return ""
}

// cloneHome is word with its leading `~` as the shell expands it; read is false for one it would not: the shell
// leaves a quoted `~` alone, and ~user is another home.
func (caller *gitGuardCaller) cloneHome(word string) (path string, read bool) {
	if !strings.HasPrefix(word, "~") {
		return word, true
	}
	if (word != "~" && !strings.HasPrefix(word, "~/")) || caller.quotesTilde() || caller.home == "" {
		return "", false
	}
	return caller.home + word[1:], true
}

func gitGuardCloneOption(word string) string {
	return "the option `" + word + "` can run code or write outside the new folder"
}

// gitGuardCloneUnread reports a word the shell would still change.
func gitGuardCloneUnread(word string) bool { return strings.ContainsAny(word, "$`*?[{") }

// gitGuardCloneWords splits clone's words into its operands, says whether the
// clone is bare, and names the first option the allowlists do not hold.
func gitGuardCloneWords(rest []string) (operands []string, bare bool, refused string) {
	for i := 0; i < len(rest); i++ {
		word := rest[i]
		switch {
		case word == "--":
			return append(operands, rest[i+1:]...), bare, ""
		case strings.HasPrefix(word, "--"):
			name, _, attached := strings.Cut(word, "=")
			switch {
			case slices.Contains(gitGuardCloneValued, name):
				if !attached {
					i++
				}
			case slices.Contains(gitGuardCloneFlags, name):
				bare = bare || name == "--bare" || name == "--mirror"
			default:
				return nil, false, word
			}
		case len(word) > 1 && word[0] == '-':
			for j := 1; j < len(word); j++ {
				if strings.IndexByte(gitGuardCloneShortValued, word[j]) >= 0 {
					if j == len(word)-1 {
						i++
					}
					break
				}
				if strings.IndexByte(gitGuardCloneShorts, word[j]) < 0 {
					return nil, false, word
				}
			}
		default:
			operands = append(operands, word)
		}
	}
	return operands, bare, ""
}
