package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// doctor.agentTools: unset or null is the default list, a file list replaces
// it whole ([] checks none), an entry doctor could not check is refused at
// load naming its index, and only a file-set list is written back.
func TestDoctorAgentToolsLoadsValidatesAndRoundTrips(t *testing.T) {
	gh := AgentTool{
		Command: "gh",
		Breaks:  "agents' GitHub reads",
		Install: map[string]string{"darwin": "brew install gh"},
	}
	for _, test := range []struct {
		name, body string
		want       []AgentTool
		source     Source
		err        string
	}{
		{name: "absent", body: "", want: DefaultAgentTools(), source: SourceDefault},
		{name: "null", body: `,"doctor":{"agentTools":null}`, want: DefaultAgentTools(), source: SourceDefault},
		{name: "empty list checks none", body: `,"doctor":{"agentTools":[]}`, want: []AgentTool{}, source: SourceFile},
		{
			name:   "a file list replaces the default",
			body:   `,"doctor":{"agentTools":[{"command":"gh","breaks":"agents' GitHub reads","install":{"darwin":"brew install gh"}}]}`,
			want:   []AgentTool{gh},
			source: SourceFile,
		},
		{
			name: "every field",
			body: `,"doctor":{"agentTools":[{"command":"python3","breaks":"b","minVersion":"3.10",` +
				`"versionArgs":["-V"],"probe":["-I","-c","import yaml"]}]}`,
			want: []AgentTool{{
				Command: "python3", Breaks: "b", MinVersion: "3.10",
				VersionArgs: []string{"-V"}, Probe: []string{"-I", "-c", "import yaml"},
			}},
			source: SourceFile,
		},
		{
			name: "empty command", body: `,"doctor":{"agentTools":[{"command":"","breaks":"b"}]}`,
			err: "doctor.agentTools[0] command must be a bare, unpadded command name",
		},
		{
			name: "padded command", body: `,"doctor":{"agentTools":[{"command":" rg","breaks":"b"}]}`,
			err: "doctor.agentTools[0] command must be a bare, unpadded command name",
		},
		{
			name: "path command", body: `,"doctor":{"agentTools":[{"command":"/usr/bin/rg","breaks":"b"}]}`,
			err: "doctor.agentTools[0] command must be a bare, unpadded command name",
		},
		{
			name: "duplicate", body: `,"doctor":{"agentTools":[{"command":"rg","breaks":"b"},{"command":"rg","breaks":"c"}]}`,
			err: "doctor.agentTools[1] duplicate command",
		},
		{
			name: "no breaks", body: `,"doctor":{"agentTools":[{"command":"rg","breaks":" "}]}`,
			err: "doctor.agentTools[0] breaks must say what agents lose without it",
		},
		{
			name: "minVersion not numeric", body: `,"doctor":{"agentTools":[{"command":"rg","breaks":"b","minVersion":"v14"}]}`,
			err: "doctor.agentTools[0] minVersion must be dotted numbers",
		},
		{
			name: "empty probe argument", body: `,"doctor":{"agentTools":[{"command":"rg","breaks":"b","probe":[""]}]}`,
			err: "doctor.agentTools[0] versionArgs and probe must hold no empty argument",
		},
		{
			name: "unknown field", body: `,"doctor":{"agentTools":[{"command":"rg","breaks":"b","min":"1"}]}`,
			err: "min",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			machine, err := loadTmuxConfig(t, test.body)
			if test.err != "" {
				if err == nil || !strings.Contains(err.Error(), test.err) {
					t.Fatalf("Load error = %v, want one containing %q", err, test.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := machine.Doctor.EffectiveAgentTools(); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("EffectiveAgentTools = %#v, want %#v", got, test.want)
			}
			if source := machine.Source(keyDoctorAgentTools); source != test.source {
				t.Fatalf("doctor.agentTools source = %q, want %q", source, test.source)
			}
			content, err := Marshal(machine, false)
			if err != nil {
				t.Fatal(err)
			}
			var document struct {
				Doctor struct {
					AgentTools *[]AgentTool `json:"agentTools"`
				} `json:"doctor"`
			}
			if err := json.Unmarshal(content, &document); err != nil {
				t.Fatal(err)
			}
			if written := document.Doctor.AgentTools != nil; written != (test.source == SourceFile) {
				t.Fatalf(
					"agentTools written = %t, want %t for source %s:\n%s",
					written,
					test.source == SourceFile,
					test.source,
					content,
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
			reloadedTools := reloaded.Doctor.EffectiveAgentTools()
			if !reflect.DeepEqual(reloadedTools, test.want) || reloaded.Source(keyDoctorAgentTools) != test.source {
				t.Fatalf("reloaded agentTools = %#v (%s), want %#v (%s)",
					reloadedTools, reloaded.Source(keyDoctorAgentTools), test.want, test.source)
			}
		})
	}
}

func TestAgentToolVersionArgumentsDefaultsToVersionFlag(t *testing.T) {
	for _, test := range []struct {
		tool AgentTool
		want []string
	}{
		{AgentTool{Command: "rg"}, []string{"--version"}},
		{AgentTool{Command: "python3", VersionArgs: []string{"-V"}}, []string{"-V"}},
	} {
		if got := test.tool.VersionArguments(); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s VersionArguments = %q, want %q", test.tool.Command, got, test.want)
		}
	}
}
