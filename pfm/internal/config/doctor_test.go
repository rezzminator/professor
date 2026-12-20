package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMarshalDoctorIgnoreWarningsRoundTrip(t *testing.T) {
	home := t.TempDir()
	machine := Defaults(home, nil)
	want := []string{"vscode-link", "vscode-settings"}
	machine.Doctor.IgnoreWarnings = want
	content, err := Marshal(machine, false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, FileName)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path, home, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded.Doctor.IgnoreWarnings, want) {
		t.Fatalf("Doctor.IgnoreWarnings = %#v, want %#v", loaded.Doctor.IgnoreWarnings, want)
	}
}

func TestMarshalDoctorWithoutIgnoreWarnings(t *testing.T) {
	machine := Defaults(t.TempDir(), nil)
	content, err := Marshal(machine, false)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]json.RawMessage
	if err := json.Unmarshal(content, &value); err != nil {
		t.Fatal(err)
	}
	if block, found := value["doctor"]; found {
		t.Fatalf("doctor block = %s, want omitted with nil IgnoreWarnings", block)
	}
}

// TestDoctorIgnoreWarningsLoadsAndValidatesAtLoad pins doctor.ignoreWarnings
// at data entry: an absent or null key is today's behaviour (nothing
// ignored, source default), and a list loads as written with source file —
// a malformed id included, which doctor reports as unknown instead of the
// whole machine config being refused.
func TestDoctorIgnoreWarningsLoadsAndValidatesAtLoad(t *testing.T) {
	for _, test := range []struct {
		name, body string
		want       []string
		source     Source
		err        string
	}{
		{name: "absent", body: "", source: SourceDefault},
		{name: "null", body: `, "doctor": {"ignoreWarnings": null}`, source: SourceDefault},
		{name: "empty block", body: `, "doctor": {}`, source: SourceDefault},
		{name: "empty list", body: `, "doctor": {"ignoreWarnings": []}`, want: []string{}, source: SourceFile},
		{
			name:   "ids",
			body:   `, "doctor": {"ignoreWarnings": ["vscode-link", "vscode-settings"]}`,
			want:   []string{"vscode-link", "vscode-settings"},
			source: SourceFile,
		},
		{name: "empty id", body: `, "doctor": {"ignoreWarnings": [""]}`, want: []string{""}, source: SourceFile},
		{
			name:   "malformed ids",
			body:   `, "doctor": {"ignoreWarnings": ["vscode-link", "vscode_link", "VSCode-link", " vscode-link"]}`,
			want:   []string{"vscode-link", "vscode_link", "VSCode-link", " vscode-link"},
			source: SourceFile,
		},
		{name: "not a string", body: `, "doctor": {"ignoreWarnings": [1]}`, err: "ignoreWarnings"},
		{name: "unknown doctor key", body: `, "doctor": {"ignore": ["vscode-link"]}`, err: "ignore"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := loadTmuxConfig(t, test.body)
			if test.err != "" {
				if err == nil || !strings.Contains(err.Error(), test.err) {
					t.Fatalf("Load error = %v, want one containing %q", err, test.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Doctor.IgnoreWarnings, test.want) {
				t.Fatalf("Doctor.IgnoreWarnings = %#v, want %#v", got.Doctor.IgnoreWarnings, test.want)
			}
			if source := got.Source(keyDoctorIgnoreWarnings); source != test.source {
				t.Fatalf("doctor.ignoreWarnings source = %q, want %q", source, test.source)
			}
		})
	}
}

func TestMarshalDoctorExplicitEmptyIgnoreWarnings(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, FileName)
	if err := os.WriteFile(path, []byte(`{"version":2,"doctor":{"ignoreWarnings":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	machine, err := Load(path, home, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := Marshal(machine, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path, home, nil)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Source(keyDoctorIgnoreWarnings) != SourceFile ||
		!reflect.DeepEqual(loaded.Doctor.IgnoreWarnings, []string{}) {
		t.Fatalf(
			"empty warning list provenance=%q value=%#v",
			loaded.Source(keyDoctorIgnoreWarnings),
			loaded.Doctor.IgnoreWarnings,
		)
	}
}

func TestDoctorAcceptedMCPLoadsValidatesAndRoundTrips(t *testing.T) {
	for _, test := range []struct{ name, item, err string }{
		{"valid", `{"path":"/chosen/account/.claude.json","server":"agent-browser","reason":"active user integration"}`, ""},
		{"relative path", `{"path":"account/.claude.json","server":"agent-browser","reason":"active"}`, "absolute"},
		{"empty server", `{"path":"/chosen/account/.claude.json","server":"","reason":"active"}`, "server"},
		{"empty reason", `{"path":"/chosen/account/.claude.json","server":"agent-browser","reason":" "}`, ""},
		{"nonclean path", `{"path":"/chosen/account/../account/.claude.json","server":"agent-browser","reason":"active"}`, "clean"},
		{"padded server", `{"path":"/chosen/account/.claude.json","server":" agent-browser","reason":"active"}`, "server"},
		{"duplicate", `{"path":"/chosen/account/.claude.json","server":"agent-browser","reason":"active"},{"path":"/chosen/account/.claude.json","server":"agent-browser","reason":"other"}`, "duplicate"},
		{"explicit empty", "", ""},
		{"unknown field", `{"path":"/chosen/account/.claude.json","server":"agent-browser","reason":"active","other":true}`, "other"},
	} {
		t.Run(test.name, func(t *testing.T) {
			machine, err := loadTmuxConfig(
				t,
				`,"doctor":{"ignoreWarnings":["vscode-link"],"acceptedMCP":[`+test.item+`]}`,
			)
			if test.err != "" {
				if err == nil || !strings.Contains(err.Error(), test.err) {
					t.Fatalf("error=%v, want %s", err, test.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			content, err := Marshal(machine, false)
			if err != nil {
				t.Fatal(err)
			}
			var document struct {
				Doctor struct {
					Accepted []AcceptedMCP `json:"acceptedMCP"`
				}
			}
			if err := json.Unmarshal(content, &document); err != nil {
				t.Fatal(err)
			}
			if machine.Source(keyDoctorAcceptedMCP) != SourceFile {
				t.Fatalf("accepted MCP source=%s", machine.Source(keyDoctorAcceptedMCP))
			}
			var want []AcceptedMCP
			if err := json.Unmarshal([]byte("["+test.item+"]"), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(machine.Doctor.AcceptedMCP, want) ||
				!reflect.DeepEqual(document.Doctor.Accepted, want) {
				t.Fatalf(
					"accepted MCP loaded=%+v encoded=%+v, want %+v",
					machine.Doctor.AcceptedMCP,
					document.Doctor.Accepted,
					want,
				)
			}
			path := filepath.Join(t.TempDir(), FileName)
			if err := os.WriteFile(path, content, 0o600); err != nil {
				t.Fatal(err)
			}
			reloaded, err := Load(path, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(reloaded.Doctor.AcceptedMCP, want) ||
				!reflect.DeepEqual(reloaded.Doctor.IgnoreWarnings, []string{"vscode-link"}) ||
				reloaded.Source(keyDoctorAcceptedMCP) != SourceFile {
				t.Fatalf("doctor roundtrip=%+v source=%s", reloaded.Doctor, reloaded.Source(keyDoctorAcceptedMCP))
			}
		})
	}
}

func TestDoctorIgnoreProjectsLoadsValidatesAndRoundTrips(t *testing.T) {
	for _, test := range []struct{ name, roots, err string }{
		{"valid", `"/work/old-project","/work/other"`, ""},
		{"explicit empty", "", ""},
		{"relative path", `"work/old-project"`, "doctor.ignoreProjects[0] must be a clean absolute path"},
		{"nonclean path", `"/work/x/../old-project"`, "doctor.ignoreProjects[0] must be a clean absolute path"},
		{"trailing slash", `"/work/old-project/"`, "doctor.ignoreProjects[0] must be a clean absolute path"},
		{"duplicate", `"/work/old-project","/work/old-project"`, "doctor.ignoreProjects[1] duplicate path"},
	} {
		t.Run(test.name, func(t *testing.T) {
			machine, err := loadTmuxConfig(t, `,"doctor":{"ignoreProjects":[`+test.roots+`]}`)
			if test.err != "" {
				if err == nil || !strings.Contains(err.Error(), test.err) {
					t.Fatalf("error=%v, want one containing %q", err, test.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			if err := json.Unmarshal([]byte("["+test.roots+"]"), &want); err != nil {
				t.Fatal(err)
			}
			if machine.Source(keyDoctorIgnoreProjects) != SourceFile ||
				!reflect.DeepEqual(machine.Doctor.IgnoreProjects, want) {
				t.Fatalf("source=%s value=%#v, want file and %#v",
					machine.Source(keyDoctorIgnoreProjects), machine.Doctor.IgnoreProjects, want)
			}
			content, err := Marshal(machine, false)
			if err != nil {
				t.Fatal(err)
			}
			var document struct {
				Doctor struct {
					IgnoreProjects []string `json:"ignoreProjects"`
				}
			}
			if err := json.Unmarshal(content, &document); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(document.Doctor.IgnoreProjects, want) {
				t.Fatalf("marshalled ignoreProjects=%#v, want %#v\n%s", document.Doctor.IgnoreProjects, want, content)
			}
		})
	}
}
