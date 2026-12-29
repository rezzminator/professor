package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMarshalDoctorIgnoreWarningsRoundTrip(t *testing.T) {
	home := t.TempDir()
	machine := Defaults(home, nil)
	machine.Doctor.IgnoreWarnings = []string{"vscode-link", "vscode-settings"}
	content, err := Marshal(machine, false)
	must(t, err)
	loaded := loadBody(t, home, string(content))
	wantEqual(t, "Doctor.IgnoreWarnings", loaded.Doctor.IgnoreWarnings, []string{"vscode-link", "vscode-settings"})
}

func TestMarshalDoctorWithoutIgnoreWarnings(t *testing.T) {
	content, err := Marshal(Defaults(t.TempDir(), nil), false)
	must(t, err)
	var value map[string]json.RawMessage
	must(t, json.Unmarshal(content, &value))
	if block, found := value["doctor"]; found {
		t.Fatalf("doctor block = %s, want omitted with nil IgnoreWarnings", block)
	}
}

// A malformed id loads as written: doctor reports it as unknown instead of the whole
// machine config being refused.
func TestDoctorIgnoreWarningsLoadsAndValidatesAtLoad(t *testing.T) {
	for _, test := range []struct {
		name, body string
		want       []string
		source     Source
		err        string
	}{
		{"absent", "", nil, SourceDefault, ""},
		{"null", `{"ignoreWarnings": null}`, nil, SourceDefault, ""},
		{"empty block", `{}`, nil, SourceDefault, ""},
		{"empty list", `{"ignoreWarnings": []}`, []string{}, SourceFile, ""},
		{
			"ids", `{"ignoreWarnings": ["vscode-link", "vscode-settings"]}`,
			[]string{"vscode-link", "vscode-settings"},
			SourceFile, "",
		},
		{"empty id", `{"ignoreWarnings": [""]}`, []string{""}, SourceFile, ""},
		{
			"malformed ids", `{"ignoreWarnings": ["vscode-link", "vscode_link", "VSCode-link", " vscode-link"]}`,
			[]string{"vscode-link", "vscode_link", "VSCode-link", " vscode-link"},
			SourceFile, "",
		},
		{"not a string", `{"ignoreWarnings": [1]}`, nil, "", "ignoreWarnings"},
		{"unknown doctor key", `{"ignore": ["vscode-link"]}`, nil, "", "ignore"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := ""
			if test.body != "" {
				body = `, "doctor": ` + test.body
			}
			got, err := loadTmuxConfig(t, body)
			if test.err != "" {
				if err == nil || !strings.Contains(err.Error(), test.err) {
					t.Fatalf("Load error = %v, want one containing %q", err, test.err)
				}
				return
			}
			must(t, err)
			wantEqual(t, "Doctor.IgnoreWarnings", got.Doctor.IgnoreWarnings, test.want)
			wantEqual(t, "source", got.Source(keyDoctorIgnoreWarnings), test.source)
			if test.source == SourceFile {
				content, err := Marshal(got, false)
				must(t, err)
				reloaded := loadBody(t, t.TempDir(), string(content))
				wantEqual(t, "reloaded", reloaded.Doctor.IgnoreWarnings, test.want)
				wantEqual(t, "reloaded source", reloaded.Source(keyDoctorIgnoreWarnings), test.source)
			}
		})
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
			must(t, err)
			content, err := Marshal(machine, false)
			must(t, err)
			var document struct {
				Doctor struct {
					Accepted []AcceptedMCP `json:"acceptedMCP"`
				}
			}
			must(t, json.Unmarshal(content, &document))
			wantEqual(t, "accepted MCP source", machine.Source(keyDoctorAcceptedMCP), SourceFile)
			var want []AcceptedMCP
			must(t, json.Unmarshal([]byte("["+test.item+"]"), &want))
			wantEqual(t, "loaded", machine.Doctor.AcceptedMCP, want)
			wantEqual(t, "encoded", document.Doctor.Accepted, want)
			reloaded := loadBody(t, t.TempDir(), string(content))
			wantEqual(t, "reloaded", reloaded.Doctor.AcceptedMCP, want)
			wantEqual(t, "reloaded ignoreWarnings", reloaded.Doctor.IgnoreWarnings, []string{"vscode-link"})
			wantEqual(t, "reloaded source", reloaded.Source(keyDoctorAcceptedMCP), SourceFile)
		})
	}
}

// An explicit empty list stays written through Marshal, never collapsing into the default.
func TestMarshalDoctorExplicitEmptyIgnoreWarnings(t *testing.T) {
	home := t.TempDir()
	content, err := Marshal(loadBody(t, home, `{"version":2,"doctor":{"ignoreWarnings":[]}}`), false)
	must(t, err)
	loaded := loadBody(t, home, string(content))
	wantEqual(t, "source", loaded.Source(keyDoctorIgnoreWarnings), SourceFile)
	wantEqual(t, "Doctor.IgnoreWarnings", loaded.Doctor.IgnoreWarnings, []string{})
}
