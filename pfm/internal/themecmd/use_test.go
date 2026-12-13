package themecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/themesync"
)

func TestUseJSONPrintsTheResultAndTheReportOrNull(t *testing.T) {
	cases := []struct {
		name       string
		fake       fakeThemesync
		wantCode   int
		wantReport bool
	}{
		{
			name: "sync on",
			fake: fakeThemesync{
				on: true, report: matrix(themesync.VerdictSource, themesync.VerdictInSync),
				use: themesync.UseResult{Value: "dark", Written: []string{twoAccounts[0]}},
			},
			wantCode: 0, wantReport: true,
		},
		{
			name:     "sync off",
			fake:     fakeThemesync{use: themesync.UseResult{Value: "dark", Written: []string{twoAccounts[0]}}},
			wantCode: 0,
		},
		{
			name: "a refusal",
			fake: fakeThemesync{
				on: true, report: matrix(themesync.VerdictSource, themesync.VerdictInSync),
				use: themesync.UseResult{
					Value: "dark", Written: []string{twoAccounts[0]},
					Refused: []themesync.ThemeListError{{Path: twoAccounts[1], Error: "disk full"}},
				},
			},
			wantCode: 1, wantReport: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			fake := tc.fake
			code := RunVerb(context.Background(), []string{"use", "dark", "--json"}, fake.deps(false), &stdout, &stderr)
			if code != tc.wantCode {
				t.Fatalf(
					"exit %d, want %d\nstdout: %s\nstderr: %s",
					code,
					tc.wantCode,
					stdout.String(),
					stderr.String(),
				)
			}
			object := decodeObject(t, stdout.String())
			var use themesync.UseResult
			if err := json.Unmarshal(object["use"], &use); err != nil || use.Value != "dark" || len(use.Written) != 1 {
				t.Fatalf("use = %s (%v)", object["use"], err)
			}
			if strings.Contains(string(object["use"]), "null") {
				t.Errorf("use holds a null: %s", object["use"])
			}
			hasReport := strings.TrimSpace(string(object["report"])) != "null"
			if hasReport != tc.wantReport {
				t.Errorf("report = %s, want present %v", object["report"], tc.wantReport)
			}
			if tc.wantCode == 1 && !strings.Contains(stderr.String(), "refused "+twoAccounts[1]+": disk full") {
				t.Errorf("stderr lacks the cause:\n%s", stderr.String())
			}
		})
	}
}
