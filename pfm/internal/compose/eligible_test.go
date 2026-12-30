package compose

import (
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/naming"
)

func TestDefaultEligibleSuppressesOnlyAnUnusedResumableClaudeRow(t *testing.T) {
	tests := []struct {
		name string
		row  Row
		want bool
	}{
		{
			name: "zero prompt transcript",
			row:  Row{Kind: ResumeClaude, Size: 4096, PromptCount: 0},
			want: false,
		},
		{
			name: "answered transcript",
			row:  Row{Kind: ResumeClaude, Size: 4096, PromptCount: 3},
			want: true,
		},
		{
			name: "live claude seat before its first prompt",
			row:  Row{Kind: LiveClaude, Name: "GATEWAY", Socket: "cc-1-2-3"},
			want: true,
		},
		{
			name: "live background claude seat",
			row:  Row{Kind: LiveClaude, BG: true, Size: 4096, PromptCount: 3},
			want: false,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := defaultEligible(test.row); got != test.want {
				t.Fatalf("defaultEligible(%+v) = %t, want %t", test.row, got, test.want)
			}
		})
	}
}

// TestDefaultViewListsEveryEligibleResume pins that the default view has no
// count cap: every unhidden resumable chat is listed however many there are,
// while killed, never-used and background chats stay hidden beside them.
func TestDefaultViewListsEveryEligibleResume(t *testing.T) {
	tests := []struct {
		view                       View
		wantClaude, wantCodex      []string
		wantKilled, wantSuppressed int
	}{
		{
			view:       DefaultView,
			wantClaude: idNumbers("claude", 35),
			wantCodex:  idNumbers("codex", 20),
			wantKilled: 1, wantSuppressed: 2,
		},
		{
			view:       AllView,
			wantClaude: append(idNumbers("claude", 35), "claude-bg", "claude-empty", "claude-killed"),
			wantCodex:  idNumbers("codex", 20),
			wantKilled: 1, wantSuppressed: 2,
		},
	}
	for _, test := range tests {
		input := capsFixtureInput()
		input.Options.View = test.view
		output := Compose(input)
		if got := rowIDs(rowsByKind(output.Rows, ResumeClaude)); !reflect.DeepEqual(got, test.wantClaude) {
			t.Errorf("view %v Claude resumes =\n%v\nwant\n%v", test.view, got, test.wantClaude)
		}
		if got := rowIDs(rowsByKind(output.Rows, ResumeCodex)); !reflect.DeepEqual(got, test.wantCodex) {
			t.Errorf("view %v Codex resumes =\n%v\nwant\n%v", test.view, got, test.wantCodex)
		}
		if output.KilledCount != test.wantKilled || output.SuppressedCount != test.wantSuppressed {
			t.Errorf(
				"view %v killed/suppressed = %d/%d, want %d/%d",
				test.view, output.KilledCount, output.SuppressedCount, test.wantKilled, test.wantSuppressed,
			)
		}
	}
}

// idNumbers names prefix-00 up to prefix-(count-1), sorted as rowIDs sorts.
func idNumbers(prefix string, count int) []string {
	ids := make([]string, 0, count)
	for index := range count {
		ids = append(ids, idNumber(prefix, index))
	}
	return ids
}

func TestGivenName(t *testing.T) {
	for _, test := range []struct {
		row  Row
		want string
	}{
		{Row{Name: "builder"}, "builder"},
		{Row{Name: "fix the login page", StandInName: true}, ""},
		{Row{Name: naming.Unnamed}, ""},
	} {
		if got := test.row.GivenName(); got != test.want {
			t.Errorf("GivenName of %q (stand-in %v) = %q, want %q", test.row.Name, test.row.StandInName, got, test.want)
		}
	}
}
