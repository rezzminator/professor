package action

import (
	"slices"
	"testing"
)

func TestCapCodexPostureKeepsTheStricterPosture(t *testing.T) {
	bypass := []string{"--no-daemon", "--dangerously-bypass-approvals-and-sandbox"}
	sandbox := func(mode string) []string { return []string{"--no-daemon", "--sandbox", mode} }
	workspace := sandbox("workspace-write")
	for _, tc := range []struct {
		name                  string
		saved, rendered, want []string
	}{
		{"none, config bypass", nil, bypass, workspace},
		{"workspace, config bypass", workspace, bypass, workspace},
		{"full auto, config bypass", []string{"--full-auto"}, bypass, workspace},
		{"bypass, config bypass", bypass, bypass, bypass},
		{"bypass, config workspace", bypass, workspace, workspace},
		{"read only, config bypass", sandbox("read-only"), bypass, sandbox("read-only")},
		{"read only, config workspace", sandbox("read-only"), workspace, sandbox("read-only")},
		{"no sandbox, config bypass", sandbox("danger-full-access"), bypass, sandbox("danger-full-access")},
		{"no sandbox, config workspace", sandbox("danger-full-access"), workspace, workspace},
		{"a prompt naming the flag", []string{"--", bypass[1]}, bypass, workspace},
	} {
		tail := []string{"--model", "gpt-9-fixture", "resume", "id"}
		got := CapCodexPosture(tc.saved, slices.Concat(tc.rendered, tail))
		if want := slices.Concat(tc.want, tail); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, want)
		}
	}
}
