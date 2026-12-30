package tokens

import (
	"bytes"
	"errors"
	"flag"
	"regexp"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/pricing"
)

const usage = `usage: pfm tokens [--since 24h|3d] [--root DIR]... [--project SUBSTR] [--family SUBSTR]
                  [--family-rx RE] [--session SID] [--top N] [--out FILE] [--view FILE] [--briefs FILE]
                  [--host-label NAME] [--prices FILE]
       pfm tokens --codex [--since 24h|3d] [--project SUBSTR] [--codex-root DIR] [--top N] [--prices FILE]
       pfm tokens --opencode [--since 24h|3d] [--project SUBSTR] [--opencode-root DIR] [--top N] [--prices FILE]
       pfm tokens --omp [--since 24h|3d] [--project SUBSTR] [--omp-root DIR] [--top N] [--prices FILE]
       pfm tokens --tree SESSION|AGENT [--worktree DIR --base SHA] [--root DIR]... [--json] [--out FILE]
                  [--prices FILE]

Audits agent transcripts: where did the tokens go? Claude Code transcripts,
Codex rollouts (--codex), OpenCode sessions (--opencode, from each message's own
token record) and omp sessions (--omp, sub-agents and omp's own side calls
included); the cost OpenCode or omp recorded is shown beside the estimate, never
in its place. All are priced from the one table pfm model-cost serves (or a saved
` + "`pfm model-cost --json --all`" + ` document / prices.json via --prices). A text report on
stdout; --out, --view and --briefs write JSON. --tree measures one Claude spawn
tree (a session and every sub-agent, or one agent and its descendants): per
agent its tokens, dollars and the bytes it wrote and read, per tree the code
lines --worktree landed against --base; --json prints its JSON document.
Exit 2 on a usage error, 1 when the table cannot load or anything could not be
read.`

// flags are the parsed command line.
type flags struct {
	hours          float64
	top            int
	project        string
	family         string
	session        string
	out            string
	view           string
	briefs         string
	familyRx       *regexp.Regexp
	familyRxSource string
	codex          bool
	codexHome      string
	opencode       bool
	opencodeRoot   string
	omp            bool
	ompRoot        string
	hostLabel      string
	roots          []string
	prices         string
	tree           string
	worktree       string
	base           string
	json           bool
}

var sinceForm = lazyregexp.MustCompile(`^(\d+(?:\.\d+)?)([hd])$`)

// listFlag collects a repeated flag in command-line order.
type listFlag []string

func (list *listFlag) String() string { return strings.Join(*list, ",") }

func (list *listFlag) Set(value string) error {
	*list = append(*list, value)
	return nil
}

// errHelp is help, -h or --help: the usage goes to stdout and the run exits 0,
// as `pfm model-cost help` does.
var errHelp = errors.New("help requested")

// readFlags reads the command line; every refusal is a usage error.
func readFlags(args []string, host string) (flags, error) {
	if len(args) == 1 && args[0] == "help" {
		return flags{}, errHelp
	}
	var stderr bytes.Buffer
	set := cli.NewFlagSet("tokens", usage, &stderr)
	since := set.String("since", "24h", "the window: a number plus h or d")
	top := set.Int("top", 12, "rows per ranked section")
	parsed := flags{}
	set.StringVar(&parsed.project, "project", "", "only runs whose project path contains SUBSTR")
	set.StringVar(&parsed.family, "family", "", "drill into the family a title, session or agent matches")
	familyRx := set.String("family-rx", ".", "--briefs: the families whose titles match RE (case-insensitive)")
	set.StringVar(&parsed.session, "session", "", "only the session whose id starts with SID")
	set.StringVar(&parsed.out, "out", "", "write the full data as JSON")
	set.StringVar(&parsed.view, "view", "", "write the per-project page dataset as JSON")
	set.StringVar(&parsed.briefs, "briefs", "", "write every brief and what its agent did as JSON")
	set.BoolVar(&parsed.codex, pricing.EngineCodex, false, "one row per Codex thread")
	set.StringVar(&parsed.codexHome, "codex-root", "", "the Codex home to read")
	set.BoolVar(&parsed.opencode, engineOpenCode, false, "one row per OpenCode session")
	set.StringVar(&parsed.opencodeRoot, "opencode-root", "", "the OpenCode root (holding opencode.db) to read")
	set.BoolVar(&parsed.omp, engineOMP, false, "one row per omp session")
	set.StringVar(&parsed.ompRoot, "omp-root", "", "the omp agent directory (holding sessions/) to read")
	set.StringVar(&parsed.hostLabel, "host-label", host, "--view: the host name the page shows")
	set.StringVar(&parsed.prices, "prices", "", "a saved price document or prices.json instead of the served table")
	set.Var((*listFlag)(&parsed.roots), "root", "a transcript root (repeatable)")
	set.StringVar(&parsed.tree, "tree", "", "measure the spawn tree a session or agent id roots")
	set.StringVar(&parsed.worktree, "worktree", "", "--tree: the checkout whose landed lines count")
	set.StringVar(&parsed.base, "base", "", "--tree: the commit --worktree's landed lines count against")
	set.BoolVar(&parsed.json, "json", false, "--tree: print the JSON document instead of the text report")
	positional, code, ok := cli.ParseFlagsAnywhere(set, args)
	if !ok {
		if code == 0 {
			return flags{}, errHelp
		}
		return flags{}, usageError("%s", usageLine(stderr.String()))
	}
	if len(positional) != 0 {
		return flags{}, usageError("unexpected argument %q", positional[0])
	}
	match := sinceForm.FindStringSubmatch(*since)
	if match == nil {
		return flags{}, usageError("--since wants a number plus h or d, e.g. 24h or 3d")
	}
	parsed.hours, _ = strconv.ParseFloat(match[1], 64)
	if match[2] == "d" {
		parsed.hours *= 24
	}
	if *top < 0 {
		return flags{}, usageError("--top wants a whole number of rows, 0 or more")
	}
	parsed.top = *top
	rx, err := regexp.Compile("(?i)" + *familyRx)
	if err != nil {
		return flags{}, usageError("--family-rx %s: %v", *familyRx, err)
	}
	parsed.familyRx, parsed.familyRxSource = rx, *familyRx
	given := map[string]bool{}
	set.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if parsed.opencode {
		for _, name := range openCodeRefuses {
			if given[name] {
				return flags{}, usageError("--opencode is its own mode: it takes no --codex, --tree, " +
					"--root, --family, --family-rx, --session, --out, --view or --briefs")
			}
		}
	} else if given["opencode-root"] {
		return flags{}, usageError("--opencode-root reads OpenCode only: pass --opencode with it")
	}
	if parsed.omp {
		for _, name := range append([]string{engineOpenCode, "opencode-root", "codex-root"}, openCodeRefuses...) {
			if given[name] {
				return flags{}, usageError("--omp is its own mode: it takes no --%s", name)
			}
		}
	} else if given["omp-root"] {
		return flags{}, usageError("--omp-root reads omp only: pass --omp with it")
	}
	return parsed, treeFlags(parsed, given)
}

// treeFlags refuses what --tree cannot honour: another mode, a window or
// filter it never applies, --worktree without --base or the reverse, and a
// --tree flag without --tree.
func treeFlags(parsed flags, given map[string]bool) error {
	if !given["tree"] {
		for _, name := range []string{"worktree", "base", "json"} {
			if given[name] {
				return usageError("--%s measures a spawn tree: pass --tree with it", name)
			}
		}
		return nil
	}
	if strings.TrimPrefix(parsed.tree, "agent-") == "" {
		return usageError("--tree wants a session id or an agent id")
	}
	for _, name := range treeRefuses {
		if given[name] {
			return usageError("--tree is its own mode: it takes no --codex, --opencode, --omp, --since, --project, " +
				"--family, --family-rx, --session, --top, --view, --briefs, --host-label, --codex-root, " +
				"--opencode-root or --omp-root")
		}
	}
	if given["worktree"] != given["base"] || (given["worktree"] && (parsed.worktree == "" || parsed.base == "")) {
		return usageError("--worktree and --base go together: pass both, each with a value, or neither")
	}
	return nil
}

// treeRefuses are the flags --tree cannot honour.
var treeRefuses = []string{
	pricing.EngineCodex, engineOpenCode, "since", "project", "family", "family-rx", "session", "top", "view",
	"briefs", "host-label", "codex-root", "opencode-root", engineOMP, "omp-root",
}

// openCodeRefuses are the flags --opencode cannot honour: another mode, or a
// Claude root, filter or output its table never reads or writes.
var openCodeRefuses = []string{
	pricing.EngineCodex, "tree", "root", "family", "family-rx", "session", "out", "view", "briefs",
}

func usageLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}
