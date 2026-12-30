package compose

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestNewRowsFollowEngineRosterMatrix(t *testing.T) {
	tests := []struct {
		name         string
		claude       []ClaudeSeat
		codex        []int
		openCode     []int
		omp          []int
		wantKinds    []Kind
		wantAccounts []int
	}{
		{name: "zero zero"},
		{
			name:         "claude only",
			claude:       []ClaudeSeat{{Account: 2, ConfigDir: "/cc/2"}, {Account: 4, ConfigDir: "/cc/4"}},
			wantKinds:    []Kind{NewClaude},
			wantAccounts: []int{4},
		},
		{
			name:         "codex only",
			codex:        []int{7, 9},
			wantKinds:    []Kind{NewCodex},
			wantAccounts: []int{9},
		},
		{
			name:         "both",
			claude:       []ClaudeSeat{{Account: 2, ConfigDir: "/cc/2"}, {Account: 4, ConfigDir: "/cc/4"}},
			codex:        []int{7, 9},
			wantKinds:    []Kind{NewClaude, NewCodex},
			wantAccounts: []int{4, 9},
		},
		{
			name:         "every engine",
			claude:       []ClaudeSeat{{Account: 2, ConfigDir: "/cc/2"}},
			codex:        []int{7},
			openCode:     []int{1},
			omp:          []int{3},
			wantKinds:    []Kind{NewClaude, NewCodex, NewOpenCode, NewOMP},
			wantAccounts: []int{2, 7, 1, 3},
		},
		{
			name:         "omp only",
			omp:          []int{3},
			wantKinds:    []Kind{NewOMP},
			wantAccounts: []int{3},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			output := Compose(Input{
				ClaudeSeats: test.claude,
				Options: Options{
					CurrentDir:          testjail.Place("/work/project"),
					PrimaryAccount:      4,
					CodexAccountIDs:     test.codex,
					PrimaryCodexAccount: 9,
					OpenCodeAccountIDs:  test.openCode,
					OMPAccountIDs:       test.omp,
				},
			})
			if len(output.Rows) != len(test.wantKinds) {
				t.Fatalf("new rows = %#v, want kinds %v", output.Rows, test.wantKinds)
			}
			for index, row := range output.Rows {
				if row.Kind != test.wantKinds[index] || row.Account != test.wantAccounts[index] {
					t.Fatalf(
						"row %d = kind %s account %d, want %s/%d",
						index,
						row.Kind,
						row.Account,
						test.wantKinds[index],
						test.wantAccounts[index],
					)
				}
			}
		})
	}
}
