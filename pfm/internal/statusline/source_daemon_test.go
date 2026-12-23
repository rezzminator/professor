package statusline

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestSourceEntryRefusesArguments(t *testing.T) {
	var stderr bytes.Buffer
	if code := SourceEntry(
		[]string{"extra"},
		&stderr,
		pfmconfig.Runtime{Paths: paths.Values{Home: t.TempDir()}},
		&paths.MapEnv{},
	); code != 2 {
		t.Fatalf("code %d, stderr %q; want 2", code, stderr.String())
	}
}

func TestEveryDaemonSourceIsComplete(t *testing.T) {
	sources := daemonSources(pfmconfig.Config{
		Statusline: pfmconfig.Statusline{Sources: []pfmconfig.StatuslineSource{weatherSpec}},
	}, t.TempDir(), &deps.FakeRunner{})
	if len(sources) == 0 {
		t.Fatal("the daemon serves no source")
	}
	seen := map[string]bool{}
	for _, source := range sources {
		if source.Name == "" || seen[source.Name] || source.TTL <= 0 || source.Timeout <= 0 || source.Fetch == nil {
			t.Errorf("source %+v: want its own name, a TTL, a timeout and a fetch", source)
		}
		seen[source.Name] = true
	}
}

func TestConfigWatchAsksForARestartOnlyOnAnEditTheSourcesAreBuiltFrom(t *testing.T) {
	root := t.TempDir()
	home, path := filepath.Join(root, "home"), filepath.Join(root, "config.json")
	write := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"version": 2}`)
	machine, err := pfmconfig.Load(path, home, nil)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	watch := &configWatch{runtime: pfmconfig.Runtime{Config: machine, Paths: paths.Values{Home: home}}, log: &log}
	const added = `{"version": 2, "statusline": {"sources": [{"name": "weather", "argv": ["w"], "ttl": "5m", "timeout": "3s"}]}}`
	for _, step := range []struct {
		name, body string
		want       bool
		told       int
	}{
		{name: "as loaded", body: `{"version": 2}`},
		{name: "an unrelated edit", body: `{"version": 2, "log": {"keepFiles": 2}}`},
		{name: "a broken edit", body: `{"version": 2,`, told: 1},
		{name: "still broken, not told twice", body: `{"version": 2,`, told: 1},
		{name: "a source added", body: added, want: true, told: 1},
	} {
		write(step.body)
		got := watch.changed()
		want := strings.Repeat(
			"pfm internal statusline-source: keeping the running sources: parse config "+path+" at byte 14: unexpected EOF\n",
			step.told,
		)
		if got != step.want || log.String() != want {
			t.Fatalf("%s: changed %t, log %q; want %t and %q", step.name, got, log.String(), step.want, want)
		}
	}
}
