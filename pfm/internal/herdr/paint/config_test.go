package paint

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

func TestHerdrIndicatorConfigCachesUnchangedBodies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	write := func(body string) {
		t.Helper()
		temp := path + ".next"
		must(t, os.WriteFile(temp, []byte(body), 0o600))
		must(t, os.Rename(temp, path))
	}
	loads := 0
	settings := herdrIndicatorConfig{path: path, load: func(path string) (pfmconfig.Runtime, error) {
		loads++
		var runtime pfmconfig.Runtime
		body, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return runtime, nil
		}
		if err != nil {
			return runtime, err
		}
		err = json.Unmarshal(body, &runtime.Config)
		return runtime, err
	}}
	write(`{"chat":{"herdrTabStatus":"text"}}`)
	for tick := 0; tick < 20; tick++ {
		if mode, err := settings.mode(); err != nil || mode != "text" {
			t.Fatalf("mode: %q, %v", mode, err)
		}
	}
	eq(t, loads, 1, "unchanged ticks loaded, bodies, want 1")
	write(`{"chat":{"herdrTabStatus":"emoji"}}`)
	if mode, err := settings.mode(); err != nil || mode != "emoji" {
		t.Fatalf("live mode edit: %q, %v", mode, err)
	}
	eq(t, loads, 2, "changed config loads")
	write(`{broken`)
	for tick := 0; tick < 2; tick++ {
		if _, err := settings.mode(); err == nil {
			t.Fatal("malformed live config hid mode error")
		}
	}
	eq(t, loads, 3, "unchanged malformed config loaded, bodies, want 3 total")
	write(`{"chat":{"herdrTabStatus":"off"}}`)
	if mode, err := settings.mode(); err != nil || mode != "off" {
		t.Fatalf("recovery: %q, %v", mode, err)
	}
	must(t, os.Remove(path))
	for tick := 0; tick < 2; tick++ {
		must(t, last2(settings.mode()))
	}
	eq(t, loads, 5, "missing config loaded, bodies, want 5 total")
	must(t, os.Mkdir(path, 0o700))
	if _, err := settings.mode(); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("directory config error=%v", err)
	}
}
