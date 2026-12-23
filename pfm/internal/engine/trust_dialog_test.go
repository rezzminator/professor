package engine

import (
	"os"
	"strings"
	"testing"
)

func TestClaudeTrustDialog(t *testing.T) {
	t.Parallel()
	const dialog = " Accessing workspace:\n\n /work/alpha\n\n" +
		" Quick safety check: Is this a project you created or one you trust?\n\n" +
		" ❯ 1. Yes, I trust this folder\n   2. No, exit\n\n Enter to confirm · Esc to cancel\n"
	body, err := os.ReadFile("testdata/claude-trust-repository.txt")
	if err != nil {
		t.Fatal(err)
	}
	repository := string(body)
	cursorOnYes := strings.NewReplacer(
		"❯ No, exit", "  No, exit",
		"  Yes, I trust this repository", "❯ Yes, I trust this repository",
	).Replace(repository)
	tests := []struct {
		name    string
		capture string
		want    bool
	}{
		{"the dialog with its exit row", dialog, true},
		{
			"the dialog's continue-without-permissions variant",
			" Accessing workspace:\n ❯ 1. Yes, I trust this folder\n   2. No, continue without these permissions\n",
			true,
		},
		{"an idle composer", "Claude\n❯ \n  ⏵⏵ bypass permissions on", false},
		{
			"a composer whose prompt only mentions the folder",
			"Claude\n❯ please say whether you trust this folder\n",
			false,
		},
		{
			"a transcript quoting the confirm row alone",
			"● the dialog offers \"Yes, I trust this folder\" on its first row\n❯ \n",
			false,
		},
		{"the repository dialog, cursor on exit", repository, true},
		{"the repository dialog, cursor on yes", cursorOnYes, true},
		{
			"a transcript quoting the repository confirm row alone",
			"● the dialog offers \"Yes, I trust this repository\" second\n❯ \n",
			false,
		},
		{
			"output talking about trusting a repository",
			"● Trust this repository? No, exit is the default.\n❯ \n",
			false,
		},
		{
			"output talking about trusting a folder beside the exit row",
			"● asked whether you trust this folder; No, exit was chosen\n❯ \n",
			false,
		},
		{"an empty pane", "", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := ClaudeTrustDialog(test.capture); got != test.want {
				t.Fatalf("ClaudeTrustDialog = %t, want %t", got, test.want)
			}
		})
	}
}
