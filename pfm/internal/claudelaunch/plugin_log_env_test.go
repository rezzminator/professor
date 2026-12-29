package claudelaunch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestReadPluginLogEnv: every config dir gets a row, a dir named twice one; a
// settings.json linked from several dirs is one physical file, its value given
// to each; an absent file, env or key and an empty value are absent, while an
// unparsable file, an env that is not an object, a value that is an object or a
// list and a settings.json that is not a regular file (a FIFO would block) are
// errors, never absent. A number or boolean reads as its text, a null is absent.
func TestReadPluginLogEnv(t *testing.T) {
	home := t.TempDir()
	store := filepath.Join(home, ".claude")
	writeAccountSettings(t, store, `{"env":{"PLUGIN_LOG_DIR":"/logs"}}`)
	linked := filepath.Join(home, "linked")
	if err := os.MkdirAll(linked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(store, "settings.json"), filepath.Join(linked, "settings.json")); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(home, "dangling")
	if err := os.MkdirAll(dangling, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "gone.json"), filepath.Join(dangling, "settings.json")); err != nil {
		t.Fatal(err)
	}
	device := filepath.Join(home, "device")
	if err := os.MkdirAll(device, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(os.DevNull, filepath.Join(device, "settings.json")); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"no-env":     `{"model":"x"}`,
		"null-env":   `{"env":null}`,
		"no-key":     `{"env":{"OTHER":"1"}}`,
		"empty":      `{"env":{"PLUGIN_LOG_DIR":""}}`,
		"invalid":    `{`,
		"env-list":   `{"env":["PLUGIN_LOG_DIR"]}`,
		"number":     `{"env":{"PLUGIN_LOG_DIR":1.50}}`,
		"boolean":    `{"env":{"PLUGIN_LOG_DIR":false}}`,
		"million":    `{"env":{"PLUGIN_LOG_DIR":1000000}}`,
		"beyond":     `{"env":{"PLUGIN_LOG_DIR":1e400}}`,
		"null-value": `{"env":{"PLUGIN_LOG_DIR":null}}`,
		"object":     `{"env":{"PLUGIN_LOG_DIR":{"at":"/logs"}}}`,
		"list":       `{"env":{"PLUGIN_LOG_DIR":["/logs"]}}`,
	}
	for name, content := range files {
		writeAccountSettings(t, filepath.Join(home, name), content)
	}
	dir := func(name string) string { return filepath.Join(home, name) }
	got := ReadPluginLogEnv([]string{
		store, linked, store + "/", dir("missing"), dangling, dir("no-env"), dir("null-env"), dir("no-key"),
		dir("empty"), dir("invalid"), dir("env-list"), dir("number"), dir("boolean"),
		dir("null-value"), dir("object"), dir("list"), device, dir("million"), dir("beyond"),
	})
	type want struct {
		dir, physical, value string
		absent               bool
		err                  string
	}
	settings := func(name string) string { return filepath.Join(dir(name), "settings.json") }
	realStore, err := filepath.EvalSymlinks(filepath.Join(store, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	physical := func(name string) string {
		path, err := filepath.EvalSymlinks(settings(name))
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	wants := []want{
		{dir: store, physical: realStore, value: "/logs"},
		{dir: linked, physical: realStore, value: "/logs"},
		{dir: dir("missing"), physical: settings("missing"), absent: true},
		{dir: dangling, physical: settings("dangling"), err: "resolve " + settings("dangling")},
		{dir: dir("no-env"), physical: physical("no-env"), absent: true},
		{dir: dir("null-env"), physical: physical("null-env"), absent: true},
		{dir: dir("no-key"), physical: physical("no-key"), absent: true},
		{dir: dir("empty"), physical: physical("empty"), absent: true},
		{dir: dir("invalid"), physical: physical("invalid"), err: "parse " + physical("invalid")},
		{dir: dir("env-list"), physical: physical("env-list"), err: physical("env-list") + ": env is not an object"},
		{dir: dir("number"), physical: physical("number"), value: "1.5"},
		{dir: dir("boolean"), physical: physical("boolean"), value: "false"},
		{dir: dir("null-value"), physical: physical("null-value"), absent: true},
		{
			dir: dir("object"), physical: physical("object"),
			err: physical("object") + ": env.PLUGIN_LOG_DIR: env value is an object or a list",
		},
		{
			dir: dir("list"), physical: physical("list"),
			err: physical("list") + ": env.PLUGIN_LOG_DIR: env value is an object or a list",
		},
		{dir: device, physical: physical("device"), err: physical("device") + " is not a regular file"},
		{dir: dir("million"), physical: physical("million"), value: "1000000"},
		{dir: dir("beyond"), physical: physical("beyond"), value: "1e400"},
	}
	if len(got) != len(wants) {
		t.Fatalf("got %d rows, want %d: %+v", len(got), len(wants), got)
	}
	for index, expect := range wants {
		row := got[index]
		if row.Dir != expect.dir || row.Settings != filepath.Join(expect.dir, "settings.json") ||
			row.Physical != expect.physical || row.Value != expect.value || row.Absent != expect.absent {
			t.Errorf("row %d = %+v, want %+v", index, row, expect)
		}
		switch {
		case expect.err == "" && row.Err != nil:
			t.Errorf("row %d (%s) err = %v, want none", index, expect.dir, row.Err)
		case expect.err != "" && (row.Err == nil || !strings.HasPrefix(row.Err.Error(), expect.err)):
			t.Errorf("row %d (%s) err = %v, want one starting %q", index, expect.dir, row.Err, expect.err)
		}
	}
}

// TestPluginLogEnv: the launching environment's value wins, else the first
// Claude account settings.json value, else none; an unreadable settings file
// is the error only while no dir gives a value.
func TestPluginLogEnv(t *testing.T) {
	home := t.TempDir()
	dir := func(name string) string { return filepath.Join(home, name) }
	writeAccountSettings(t, dir("configured"), `{"env":{"PLUGIN_LOG_DIR":"/configured"}}`)
	writeAccountSettings(t, dir("other"), `{"env":{"PLUGIN_LOG_DIR":"/other"}}`)
	writeAccountSettings(t, dir("no-key"), `{"env":{"OTHER":"1"}}`)
	writeAccountSettings(t, dir("invalid"), `{`)
	writeAccountSettings(t, dir("relative"), `{"env":{"PLUGIN_LOG_DIR":"logs"}}`)
	writeAccountSettings(t, dir("number"), `{"env":{"PLUGIN_LOG_DIR":7}}`)
	for _, test := range []struct {
		name    string
		environ []string
		dirs    []string
		want    []string
		err     string
	}{
		{
			"configured",
			[]string{"HOME=" + home},
			[]string{dir("missing"), dir("configured"), dir("other")},
			[]string{"PLUGIN_LOG_DIR=/configured"},
			"",
		},
		{
			"launching environment wins",
			[]string{"PLUGIN_LOG_DIR=/explicit"},
			[]string{dir("configured")},
			[]string{"PLUGIN_LOG_DIR=/explicit"},
			"",
		},
		{
			"empty launching value is unset",
			[]string{"PLUGIN_LOG_DIR="},
			[]string{dir("configured")},
			[]string{"PLUGIN_LOG_DIR=/configured"},
			"",
		},
		{
			"relative launching value gives way to the accounts",
			[]string{"PLUGIN_LOG_DIR=logs"},
			[]string{dir("configured")},
			[]string{"PLUGIN_LOG_DIR=/configured"},
			"",
		},
		{
			"relative launching value alone",
			[]string{"PLUGIN_LOG_DIR=logs"},
			[]string{dir("no-key")},
			nil,
			`launching environment: PLUGIN_LOG_DIR "logs" is not absolute`,
		},
		{
			"explicit without any config",
			[]string{"PLUGIN_LOG_DIR=/explicit"},
			nil,
			[]string{"PLUGIN_LOG_DIR=/explicit"},
			"",
		},
		{"unconfigured", []string{"HOME=" + home}, []string{dir("missing"), dir("no-key")}, nil, ""},
		{"unreadable alone", nil, []string{dir("invalid")}, nil, "parse " + filepath.Join(dir("invalid"), "settings.json")},
		{
			"relative alone", nil,
			[]string{dir("relative")},
			nil,
			filepath.Join(dir("relative"), "settings.json") + `: env.PLUGIN_LOG_DIR "logs" is not absolute`,
		},
		{
			"number is a relative folder", nil,
			[]string{dir("number")},
			nil,
			filepath.Join(dir("number"), "settings.json") + `: env.PLUGIN_LOG_DIR "7" is not absolute`,
		},
		{
			"relative then configured", nil,
			[]string{dir("relative"), dir("configured")},
			[]string{"PLUGIN_LOG_DIR=/configured"},
			"",
		},
		{
			"unreadable then configured", nil,
			[]string{dir("invalid"), dir("configured")},
			[]string{"PLUGIN_LOG_DIR=/configured"},
			"",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := PluginLogEnv(test.environ, test.dirs)
			if !slices.Equal(got, test.want) {
				t.Errorf("PluginLogEnv = %q, want %q", got, test.want)
			}
			switch {
			case test.err == "" && err != nil:
				t.Errorf("err = %v, want none", err)
			case test.err != "" && (err == nil || !strings.HasPrefix(err.Error(), test.err)):
				t.Errorf("err = %v, want one starting %q", err, test.err)
			}
		})
	}
}
