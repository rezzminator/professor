package claudelaunch

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail/sourcesweep"
)

// Readers and the two documented headless argv owners may name only the
// literal they consume. An entry that goes stale fails with the same sweep.
type launchLiteralAllowance struct {
	reason   string
	literals []string
}

// ompValueFlagWords is internal/engine/screen.go's ompValueFlags literal, word for word.
const ompValueFlagWords = `--cwd --fork --provider --model --smol --slow --preset --prewalk-into
		--plan-yolo-into --api-key --system-prompt --system-prompt-template --append-system-prompt --agent-name
		--provider-session-id --prompt-cache-key --session-dir --session-id --resume-prefix --output-schema
		--config --add-dir --hook --skill --extension -e --trusted-extension --plugin-dir --goal --max-time
		--warn-cost --max-cost --service-tier --spinner-interval --max-fps --motion --prepaint --models --tools
		--thinking --skills --only-mcp --approval-mode --output-schema-mode`

var launchLiteralReaders = map[string]launchLiteralAllowance{
	"cmd/pfm/chat_satellite_command.go": {"parses branch input", []string{
		"usage: pfm chat branch [--engine claude|codex] [--session-id ID] [--cwd DIR] ",
		"pfm chat branch: no ambient session id; pass --engine and --session-id",
		"pfm chat branch: --session-id is required and must be one safe line",
	}},
	"internal/action/codex_args.go":   {"strips the OpenCode port", []string{"CLAUDE_CODE_SSE_PORT"}},
	"internal/action/headless_omp.go": {"omp's own session flags", []string{"--resume", "--session-id"}},
	"internal/action/synth.go": {"parses launcher argv", []string{
		"--session-id", "--session-id=", "--fork-session", "--resume",
	}},
	"internal/installer/vscode_profile.go": {"pins every terminal-profile env shape pfm wrote", []string{
		"CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_CHILD_SESSION",
	}},
	"internal/config/scope_unread.go": {
		"names the claude.settings path of each retired key in its doctor warning",
		[]string{
			"claude.settings.env.CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION",
			"claude.settings.env.CLAUDE_CODE_AUTO_COMPACT_WINDOW",
			"claude.settings.env.ANTHROPIC_SMALL_FAST_MODEL",
			"claude.settings.env.CLAUDE_CODE_TMUX_TRUECOLOR",
			"claude.settings.env.CLAUDE_CODE_NATIVE_CURSOR",
			"claude.settings.env.CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH",
			"claude.settings.env.CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS",
		},
	},
	"internal/doctor/remote_control.go": {"reads launch environment to diagnose Remote Control blockers", []string{
		"ANTHROPIC_BASE_URL", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC",
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
	}},
	"internal/doctor/harness_prompt.go": {"fixed headless capture argv and drift diagnosis", []string{
		"--mcp-config", "the CLI answered from the real endpoint and ignored ANTHROPIC_BASE_URL",
	}},
	"internal/doctor/spawn_audit.go": {"diagnoses parsed launch values", []string{
		"argv carries --system-prompt-file and registry payload",
		"lean prompt armed in the --settings payload and registry hooks",
		"no --system-prompt-file prompt material", "CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT",
		"lean prompt missing from the --settings payload", "missing --settings ",
	}},
	"internal/engine/builtin.go": {"descriptor reads session identity", []string{"CLAUDE_CODE_SESSION_ID"}},
	"internal/engine/screen.go":  {"parses omp argv for the flags that take a value", []string{ompValueFlagWords}},
	"internal/gather/agents.go": {
		"reads process argv", []string{"--resume", "--session-id", "--session-id=", "--resume="},
	},
	"internal/gather/ompsession.go": {"reads omp process argv", []string{"--resume", "--session-id"}},
	"internal/headless/run/opencode_config.go": {
		"parses OpenCode argv", []string{"--dangerously-skip-permissions"},
	},
	"internal/headless/run/run.go": {"documented headless argv owner", []string{
		"--system-prompt-file",
	}},
	"internal/mockengine/claude.go": {
		"mock argv",
		[]string{
			"--settings", "--system-prompt-file", "--session-id", "--mcp-config",
			"--resume", "--fork-session", "--remote-control", "CLAUDE_CODE_SESSION_ID=",
		},
	},
	"internal/mockengine/claude_api.go": {
		"mock reads the env the real CLI reads",
		[]string{"ANTHROPIC_BASE_URL", "ANTHROPIC_API_KEY", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"},
	},
	"internal/mockengine/claude_live.go": {
		"mock sets the env the real CLI sets", []string{"CLAUDE_CODE_MESSAGING_SOCKET"},
	},
	"internal/mockengine/omp.go": {"mock argv of omp", []string{"--resume", "--session-id"}},
	"internal/resolve/whoami.go": {"reads caller session identity", []string{"CLAUDE_CODE_SESSION_ID"}},
	"internal/statusline/render.go": {"reads engine telemetry", []string{
		"ANTHROPIC_MODEL",
	}},
	"internal/testjail/launch_shell.go": {"pins the launch shell", []string{"CLAUDE_CODE_SHELL"}},
	"internal/testjail/unitnet.go":      {"clears the ambient identity", []string{"CLAUDE_CODE_SESSION_ID"}},
}

var launchEnvFamily = regexp.MustCompile(
	`(?:CLAUDE_CODE_|ANTHROPIC_|ENABLE_PROMPT_CACHING_|FORCE_PROMPT_CACHING_)[A-Z0-9_]*`,
)

var launchFlags = []string{
	"--settings", "--mcp-config", "--session-id", "--fork-session",
	"--system-prompt-file", "--allow-dangerously-skip-permissions",
	"--dangerously-skip-permissions", "--resume", "--remote-control",
}

func launchLiteral(value string) bool {
	if launchEnvFamily.MatchString(value) {
		return true
	}
	for _, flag := range launchFlags {
		if strings.Contains(value, flag) {
			return true
		}
	}
	return false
}

func TestNoLaunchLiteralOutsideRegistry(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate launch sweep source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "..", ".."))
	seen := map[string]map[string]bool{}
	var hits []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if rel == "internal/claudelaunch" || sourcesweep.SkipDir(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		positions := token.NewFileSet()
		file, err := parser.ParseFile(positions, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(literal.Value)
			if err != nil {
				hits = append(hits, fmt.Sprintf("%s:%d: unquote: %v", rel, positions.Position(literal.Pos()).Line, err))
				return true
			}
			if !launchLiteral(value) {
				return true
			}
			if allowance, allowed := launchLiteralReaders[rel]; allowed &&
				strings.TrimSpace(allowance.reason) != "" && slices.Contains(allowance.literals, value) {
				if seen[rel] == nil {
					seen[rel] = map[string]bool{}
				}
				seen[rel][value] = true
				return true
			}
			hits = append(hits, fmt.Sprintf("%s:%d: %q", rel, positions.Position(literal.Pos()).Line, value))
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("launch literal sweep of %s failed — a failure to look, not a clean result: %v", root, err)
	}
	for file, allowance := range launchLiteralReaders {
		for _, literal := range allowance.literals {
			if strings.TrimSpace(allowance.reason) == "" || !seen[file][literal] {
				hits = append(hits, fmt.Sprintf("stale allow-list entry %s: %q (%s)", file, literal, allowance.reason))
			}
		}
	}
	if len(hits) != 0 {
		sort.Strings(hits)
		for _, hit := range hits {
			t.Error(hit)
		}
		t.Fatalf("launch literal sweep: %d findings", len(hits))
	}
}
