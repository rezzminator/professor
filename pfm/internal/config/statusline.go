package config

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// The status-line source daemon's built-in sources: a configured one may take
// neither name.
const (
	StatuslineSourceGit        = "git"
	StatuslineSourceCodexQuota = "codex-quota"
)

// The bounds of statusline.sources: how many, and each one's ttl and timeout.
const (
	MaxStatuslineSources     = 16
	MinStatuslineTTL         = time.Second
	MaxStatuslineTTL         = 24 * time.Hour
	MinStatuslineTimeout     = 100 * time.Millisecond
	MaxStatuslineTimeout     = time.Minute
	keyStatuslineSources     = "statusline.sources"
	statuslineSourceNameForm = "1-32 letters, digits, - or _, starting with a letter or digit"
)

var statuslineSourceName = lazyregexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

// Statusline is the statusline block.
type Statusline struct {
	Sources []StatuslineSource
}

// StatuslineSource is one command the source daemon runs, with no shell, once
// per TTL for every chat; its first output line is a status-line row.
type StatuslineSource struct {
	Name    string
	Argv    []string
	TTL     time.Duration
	Timeout time.Duration
}

type rawStatusline struct {
	Sources *[]rawStatuslineSource `json:"sources,omitempty"`
}

type rawStatuslineSource struct {
	Name    string   `json:"name"`
	Argv    []string `json:"argv"`
	TTL     string   `json:"ttl"`
	Timeout string   `json:"timeout"`
}

// applyStatusline validates statusline.sources and applies them to result.
func applyStatusline(result *Config, raw *rawStatusline) error {
	if raw == nil || raw.Sources == nil {
		return nil
	}
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("config %s: %s"+format, append([]any{result.Path, keyStatuslineSources}, args...)...)
	}
	if len(*raw.Sources) > MaxStatuslineSources {
		return refuse(" holds %d sources, at most %d", len(*raw.Sources), MaxStatuslineSources)
	}
	sources := make([]StatuslineSource, 0, len(*raw.Sources))
	taken := []string{StatuslineSourceGit, StatuslineSourceCodexQuota}
	for index, value := range *raw.Sources {
		switch {
		case !statuslineSourceName.MatchString(value.Name):
			return refuse("[%d].name must be %s, got %q", index, statuslineSourceNameForm, value.Name)
		case slices.Contains(taken, value.Name):
			return refuse("[%d].name %q is already a source's name", index, value.Name)
		case len(value.Argv) == 0 || strings.TrimSpace(value.Argv[0]) == "":
			return refuse("[%d].argv must name a command", index)
		case slices.ContainsFunc(value.Argv, func(arg string) bool { return strings.ContainsRune(arg, 0) }):
			return refuse("[%d].argv holds a NUL byte", index)
		}
		ttl, err := time.ParseDuration(value.TTL)
		if err != nil || ttl < MinStatuslineTTL || ttl > MaxStatuslineTTL {
			return refuse("[%d].ttl must be a Go duration from %s to %s, got %q",
				index, MinStatuslineTTL, MaxStatuslineTTL, value.TTL)
		}
		timeout, err := time.ParseDuration(value.Timeout)
		if err != nil || timeout < MinStatuslineTimeout || timeout > MaxStatuslineTimeout {
			return refuse("[%d].timeout must be a Go duration from %s to %s, got %q",
				index, MinStatuslineTimeout, MaxStatuslineTimeout, value.Timeout)
		}
		taken = append(taken, value.Name)
		sources = append(sources, StatuslineSource{Name: value.Name, Argv: value.Argv, TTL: ttl, Timeout: timeout})
	}
	result.Statusline.Sources = sources
	result.Sources[keyStatuslineSources] = SourceFile
	return nil
}

// marshalStatusline writes the statusline block only when the file set it, so
// `pfm config init` stays decodable by a pfm that predates the key.
func marshalStatusline(config Config, value map[string]any) {
	if config.Source(keyStatuslineSources) != SourceFile {
		return
	}
	sources := make([]map[string]any, 0, len(config.Statusline.Sources))
	for _, source := range config.Statusline.Sources {
		sources = append(sources, map[string]any{
			"name": source.Name, "argv": source.Argv,
			"ttl": source.TTL.String(), "timeout": source.Timeout.String(),
		})
	}
	value["statusline"] = map[string]any{"sources": sources}
}

// StatuslineSummary is the `pfm config show` line: the configured sources by
// name, never their argv.
func (config Config) StatuslineSummary() string {
	names := make([]string, 0, len(config.Statusline.Sources))
	for _, source := range config.Statusline.Sources {
		names = append(names, source.Name)
	}
	if len(names) == 0 {
		names = append(names, "none")
	}
	source := config.Source(keyStatuslineSources)
	if source == "" {
		source = SourceDefault
	}
	return fmt.Sprintf("config %s=%s (%s)\n", keyStatuslineSources, strings.Join(names, ","), source)
}
