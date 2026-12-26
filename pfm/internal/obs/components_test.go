package obs

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// The component names, in order and spelling: a wrapper naming anything else is refused.
func TestComponentsPinsTheSpecRegistry(t *testing.T) {
	want := []string{
		"cli", "mcp", "http.in", "http.out", "runner", "tmux", "hooks", "db", "installer", "state",
	}
	if strings.Join(Components, ",") != strings.Join(want, ",") {
		t.Fatalf("Components = %v, want %v", Components, want)
	}
	for _, name := range want {
		if !KnownComponent(name) {
			t.Fatalf("KnownComponent(%q) = false", name)
		}
	}
	for _, name := range []string{"", "http", "HTTP.IN", "database", "installer "} {
		if KnownComponent(name) {
			t.Fatalf("KnownComponent(%q) = true", name)
		}
	}
	if FieldComp != "comp" || !Declared(FieldComp) {
		t.Fatalf("FieldComp = %q declared=%t, want the declared key comp", FieldComp, Declared(FieldComp))
	}
}

// Build default < config log.level < PFM_LOG_LEVEL for the global; config
// log.components < PFM_LOG_COMPONENTS per component; a component without its
// own level inherits the global and its source.
func TestResolveLevelsPrecedence(t *testing.T) {
	build := func(level slog.Level) LevelInForce { return LevelInForce{level, SourceBuild} }
	config := func(level slog.Level) LevelInForce { return LevelInForce{level, SourceConfig} }
	env := func(level slog.Level) LevelInForce { return LevelInForce{level, SourceEnv} }
	for _, row := range []struct {
		name            string
		policy          Policy
		env             map[string]string
		global, mcp, db LevelInForce
	}{
		{
			"alpha build defaults to debug everywhere",
			Policy{Version: "1.2.3-alpha"},
			nil,
			build(slog.LevelDebug), build(slog.LevelDebug), build(slog.LevelDebug),
		},
		{
			"release build defaults to info",
			Policy{Version: "1.2.3"},
			nil,
			build(slog.LevelInfo), build(slog.LevelInfo), build(slog.LevelInfo),
		},
		{
			"config level over the build, config component over the config level",
			Policy{Version: "1.2.3-alpha", Level: "warning", Components: map[string]string{"mcp": "debug"}},
			nil,
			config(slog.LevelWarn), config(slog.LevelDebug), config(slog.LevelWarn),
		},
		{
			"env level over config level; env components over config components",
			Policy{Version: "1.2.3", Level: "error", Components: map[string]string{"mcp": "debug", "db": "warn"}},
			map[string]string{paths.EnvLogLevel: "info", paths.EnvLogComponents: " mcp = off ,db=debug,"},
			env(slog.LevelInfo), env(LevelOff), env(slog.LevelDebug),
		},
		{
			"alpha debug applies only when the config carries no level",
			Policy{Version: "1.2.3-alpha", Level: "info"},
			nil,
			config(slog.LevelInfo), config(slog.LevelInfo), config(slog.LevelInfo),
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			levels, err := ResolveLevels(row.policy, &paths.MapEnv{Values: row.env})
			if err != nil {
				t.Fatalf("ResolveLevels error = %v", err)
			}
			got := []LevelInForce{levels.Global, levels.For("mcp"), levels.For("db"), levels.For("")}
			if want := []LevelInForce{row.global, row.mcp, row.db, row.global}; !slices.Equal(got, want) {
				t.Fatalf("global, mcp, db, unscoped = %+v, want %+v", got, want)
			}
			if len(levels.ByComponent) != len(Components) {
				t.Fatalf("ByComponent holds %d entries, want one per registered component", len(levels.ByComponent))
			}
		})
	}
}

// An unknown component or level is an error naming the accepted values and the
// setting that stays in force; two bad settings are both reported.
func TestResolveLevelsRefusesUnknownValuesNamingWhatStays(t *testing.T) {
	levelNames, components := "debug, info, warn, warning, error, off", strings.Join(Components, ", ")
	release := Policy{Version: "1.2.3"}
	for _, row := range []struct {
		name   string
		policy Policy
		env    map[string]string
		want   []string
	}{
		{
			"bad env level keeps the config level",
			Policy{Version: "1.2.3", Level: "warn"},
			map[string]string{paths.EnvLogLevel: "chatty"},
			[]string{paths.EnvLogLevel, `"chatty"`, levelNames, "keeping warn from config"},
		},
		{
			"unknown env component keeps the components map",
			release,
			map[string]string{paths.EnvLogComponents: "database=off"},
			[]string{paths.EnvLogComponents, `"database"`, components, "keeping info from build"},
		},
		{
			"env component without a level", release,
			map[string]string{paths.EnvLogComponents: "mcp"},
			[]string{paths.EnvLogComponents, `"mcp"`, "<comp>=<level>", "keeping info from build"},
		},
		{
			"bad config component level keeps the global",
			Policy{Version: "1.2.3", Components: map[string]string{"db": "loud"}},
			nil,
			[]string{"log.components.db", `"loud"`, levelNames, "keeping info from build"},
		},
		{
			"unknown config component",
			Policy{Version: "1.2.3", Components: map[string]string{"sql": "off"}},
			nil,
			[]string{"log.components", `"sql"`, components},
		},
		{
			"two bad settings", release,
			map[string]string{paths.EnvLogLevel: "chatty", paths.EnvLogComponents: "db=loud"},
			[]string{"chatty", "loud"},
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			levels, err := ResolveLevels(row.policy, &paths.MapEnv{Values: row.env})
			if err == nil {
				t.Fatalf("ResolveLevels accepted %+v %v", row.policy, row.env)
			}
			for _, want := range row.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not carry %q", err, want)
				}
			}
			if levels.For("db").Level == LevelOff {
				t.Errorf("a refused value was applied: %+v", levels)
			}
		})
	}
}

// Through the real file: `off` writes nothing for its component, `debug` dumps for
// its component alone, `warn` passes an ERROR, the rest take the global.
func TestPerComponentControl(t *testing.T) {
	finish, path := openIn(t, t.TempDir(), Settings{
		Cmd: "chat", Version: "1.2.3", Level: "info",
		Components: map[string]string{"mcp": "debug", "db": "off", "tmux": "warn"},
	})
	ctx := context.Background()
	Logger(Component(ctx, "mcp")).Debug("mcp.dumped")
	Logger(Component(ctx, "db")).Error("db.silenced")
	Logger(Component(ctx, "tmux")).Error("tmux.error.passes")
	Logger(Component(ctx, "tmux")).Info("tmux.info.dropped")
	Logger(Component(ctx, "runner")).Debug("runner.debug.dropped")
	Logger(Component(ctx, "runner")).Info("runner.info.passes")
	// A record that names its component as a plain attribute, not through
	// Component(ctx): the component's level still applies.
	Logger(ctx).Error("db.attr.silenced", FieldComp, "db")
	Logger(ctx).Debug("unscoped.debug.dropped")
	finish(0)

	if got, want := messages(
		readLog(t, path),
	), "cmd.start mcp.dumped@mcp tmux.error.passes@tmux runner.info.passes@runner cmd.exit"; got != want {
		t.Fatalf("records = %q, want %q", got, want)
	}
}

// Enabled lets a middleware skip building a DEBUG dump nobody will keep.
func TestEnabledAnswersPerComponent(t *testing.T) {
	finish, _ := openIn(t, t.TempDir(), Settings{
		Cmd: "chat", Version: "1.2.3", Level: "info", Components: map[string]string{"mcp": "debug", "db": "off"},
	})
	defer finish(0)
	ctx := context.Background()
	for _, testCase := range []struct {
		comp  string
		level Level
		want  bool
	}{
		{"mcp", slog.LevelDebug, true},
		{"runner", slog.LevelDebug, false},
		{"runner", slog.LevelInfo, true},
		{"db", slog.LevelError, false},
		{"", slog.LevelInfo, true},
	} {
		if got := Enabled(ctx, testCase.comp, testCase.level); got != testCase.want {
			t.Fatalf("Enabled(%q, %v) = %t, want %t", testCase.comp, testCase.level, got, testCase.want)
		}
	}
	if Enabled(context.Background(), "mcp", slog.LevelDebug) != true {
		t.Fatal("Enabled ignored the process logger")
	}
}

func TestEnabledIsFalseBeforeTheLogOpens(t *testing.T) {
	// The process scope this test sees is whatever an earlier test left; pin
	// the discarding one explicitly.
	processMutex.Lock()
	previous := process
	process = &scope{logger: slog.New(discardHandler{}), timing: previous.timing}
	processMutex.Unlock()
	t.Cleanup(func() {
		processMutex.Lock()
		process = previous
		processMutex.Unlock()
	})
	if Enabled(context.Background(), "mcp", slog.LevelError) {
		t.Fatal("Enabled = true against the discarding logger")
	}
}
