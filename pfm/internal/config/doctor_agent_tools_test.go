package config

import (
	"encoding/json"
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
		{"absent", "", DefaultAgentTools(), SourceDefault, ""},
		{"null", `null`, DefaultAgentTools(), SourceDefault, ""},
		{"empty list checks none", `[]`, []AgentTool{}, SourceFile, ""},
		{
			"a file list replaces the default",
			`[{"command":"gh","breaks":"agents' GitHub reads","install":{"darwin":"brew install gh"}}]`,
			[]AgentTool{gh},
			SourceFile, "",
		},
		{
			"every field",
			`[{"command":"python3","breaks":"b","minVersion":"3.10","versionArgs":["-V"],"probe":["-I","-c","import yaml"]}]`,
			[]AgentTool{{
				Command: "python3", Breaks: "b", MinVersion: "3.10",
				VersionArgs: []string{"-V"}, Probe: []string{"-I", "-c", "import yaml"},
			}},
			SourceFile, "",
		},
		{
			"empty command", `[{"command":"","breaks":"b"}]`, nil, "",
			"doctor.agentTools[0] command must be a bare, unpadded command name",
		},
		{
			"padded command", `[{"command":" rg","breaks":"b"}]`, nil, "",
			"doctor.agentTools[0] command must be a bare, unpadded command name",
		},
		{
			"path command", `[{"command":"/usr/bin/rg","breaks":"b"}]`, nil, "",
			"doctor.agentTools[0] command must be a bare, unpadded command name",
		},
		{
			"duplicate", `[{"command":"rg","breaks":"b"},{"command":"rg","breaks":"c"}]`, nil, "",
			"doctor.agentTools[1] duplicate command",
		},
		{
			"no breaks", `[{"command":"rg","breaks":" "}]`, nil, "",
			"doctor.agentTools[0] breaks must say what agents lose without it",
		},
		{
			"minVersion not numeric", `[{"command":"rg","breaks":"b","minVersion":"v14"}]`, nil, "",
			"doctor.agentTools[0] minVersion must be dotted numbers",
		},
		{
			"empty probe argument", `[{"command":"rg","breaks":"b","probe":[""]}]`, nil, "",
			"doctor.agentTools[0] versionArgs and probe must hold no empty argument",
		},
		{"unknown field", `[{"command":"rg","breaks":"b","min":"1"}]`, nil, "", "min"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := ""
			if test.body != "" {
				body = `,"doctor":{"agentTools":` + test.body + `}`
			}
			machine, err := loadTmuxConfig(t, body)
			if test.err != "" {
				if err == nil || !strings.Contains(err.Error(), test.err) {
					t.Fatalf("Load error = %v, want one containing %q", err, test.err)
				}
				return
			}
			must(t, err)
			wantEqual(t, "EffectiveAgentTools", machine.Doctor.EffectiveAgentTools(), test.want)
			wantEqual(t, "source", machine.Source(keyDoctorAgentTools), test.source)
			content, err := Marshal(machine, false)
			must(t, err)
			var document struct {
				Doctor struct {
					AgentTools *[]AgentTool `json:"agentTools"`
				} `json:"doctor"`
			}
			must(t, json.Unmarshal(content, &document))
			wantEqual(t, "agentTools written", document.Doctor.AgentTools != nil, test.source == SourceFile)
			reloaded := loadBody(t, t.TempDir(), string(content))
			wantEqual(t, "reloaded agentTools", reloaded.Doctor.EffectiveAgentTools(), test.want)
			wantEqual(t, "reloaded source", reloaded.Source(keyDoctorAgentTools), test.source)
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
		wantEqual(t, test.tool.Command+" VersionArguments", test.tool.VersionArguments(), test.want)
	}
}
