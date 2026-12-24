package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestStatuslineSourcesAreRefusedWithTheirFault(t *testing.T) {
	entry := func(name, argv, ttl, timeout string) string {
		return `{"name":"` + name + `","argv":` + argv + `,"ttl":"` + ttl + `","timeout":"` + timeout + `"}`
	}
	block := func(entries ...string) string {
		return `, "statusline": {"sources": [` + strings.Join(entries, ",") + `]}`
	}
	good := entry("weather", `["w"]`, "1s", "100ms")
	many := make([]string, MaxStatuslineSources+1)
	for index := range many {
		many[index] = entry("s"+strings.Repeat("x", index), `["w"]`, "1s", "1s")
	}
	for _, tc := range []struct{ name, body, err string }{
		{name: "lower bounds", body: block(good)},
		{name: "upper bounds", body: block(entry("a", `["w"]`, "24h", "1m"))},
		{name: "as many as allowed", body: block(many[:MaxStatuslineSources]...)},
		{name: "too many", body: block(many...), err: " holds 17 sources, at most 16"},
		{name: "empty name", body: block(entry("", `["w"]`, "1s", "1s")), err: `[0].name must be 1-32 letters, digits, - or _, starting with a letter or digit, got ""`},
		{name: "built-in name", body: block(entry("git", `["w"]`, "1s", "1s")), err: `[0].name "git" is already a source's name`},
		{name: "name twice", body: block(good, good), err: `[1].name "weather" is already a source's name`},
		{name: "no argv", body: block(entry("a", `[]`, "1s", "1s")), err: "[0].argv must name a command"},
		{name: "blank command", body: block(entry("a", `[" "]`, "1s", "1s")), err: "[0].argv must name a command"},
		{name: "NUL", body: block(entry("a", `["w","\u0000"]`, "1s", "1s")), err: "[0].argv holds a NUL byte"},
		{name: "ttl short", body: block(entry("a", `["w"]`, "999ms", "1s")), err: `[0].ttl must be a Go duration from 1s to 24h0m0s, got "999ms"`},
		{name: "ttl long", body: block(entry("a", `["w"]`, "24h1s", "1s")), err: `[0].ttl must be a Go duration from 1s to 24h0m0s, got "24h1s"`},
		{name: "ttl negative", body: block(entry("a", `["w"]`, "-5s", "1s")), err: `[0].ttl must be a Go duration from 1s to 24h0m0s, got "-5s"`},
		{name: "timeout short", body: block(entry("a", `["w"]`, "1s", "99ms")), err: `[0].timeout must be a Go duration from 100ms to 1m0s, got "99ms"`},
		{name: "timeout long", body: block(entry("a", `["w"]`, "1s", "61s")), err: `[0].timeout must be a Go duration from 100ms to 1m0s, got "61s"`},
		{name: "no timeout", body: block(entry("a", `["w"]`, "1s", "")), err: `[0].timeout must be a Go duration from 100ms to 1m0s, got ""`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "home")
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(`{"version": 2`+tc.body+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := Load(path, home, nil)
			if tc.err == "" {
				if err != nil || len(got.Statusline.Sources) == 0 {
					t.Fatalf("sources %+v, err %v; want them loaded", got.Statusline.Sources, err)
				}
				return
			}
			want := "config " + path + ": statusline.sources" + tc.err
			if err == nil || err.Error() != want {
				t.Fatalf("err %v, want %q", err, want)
			}
		})
	}
	for _, unknown := range []string{
		`, "statusline": {"source": []}`,
		block(`{"name":"a","argv":["w"],"ttl":"1s","timeout":"1s","shell":true}`),
	} {
		if _, err := loadTmuxConfig(t, unknown); err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("%s: err %v, want an unknown field refused", unknown, err)
		}
	}
}

func TestStatuslineSourcesSurviveMarshalAndShowByName(t *testing.T) {
	loaded, err := loadTmuxConfig(
		t,
		`, "statusline": {"sources": [{"name":"weather","argv":["w","-s"],"ttl":"5m","timeout":"3s"}]}`,
	)
	if err != nil {
		t.Fatal(err)
	}
	body, err := Marshal(loaded, false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path, filepath.Join(t.TempDir(), "home"), nil)
	want := []StatuslineSource{
		{Name: "weather", Argv: []string{"w", "-s"}, TTL: 5 * time.Minute, Timeout: 3 * time.Second},
	}
	if err != nil || !reflect.DeepEqual(again.Statusline.Sources, want) {
		t.Fatalf("reloaded %+v (%v), want %+v", again.Statusline.Sources, err, want)
	}
	shown, err := Marshal(loaded, true)
	var document struct {
		Statusline struct {
			Sources []struct{ Argv []string }
		}
	}
	if err != nil || json.Unmarshal(shown, &document) != nil || len(document.Statusline.Sources) != 1 ||
		!reflect.DeepEqual(document.Statusline.Sources[0].Argv, []string{"w", "<redacted>"}) {
		t.Fatalf("redacted output %s, err %v; want the command and its argument redacted", shown, err)
	}
	if got, line := again.StatuslineSummary(), "config statusline.sources=weather (file)\n"; got != line {
		t.Fatalf("summary %q, want %q", got, line)
	}
	if got, line := (Config{}).StatuslineSummary(), "config statusline.sources=none (default)\n"; got != line {
		t.Fatalf("summary %q, want %q", got, line)
	}
}
