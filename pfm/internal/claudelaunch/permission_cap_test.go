package claudelaunch

import (
	"slices"
	"testing"
)

// A restore never has more permission than the chat had, nor more than the
// config gives now; a mode only a person types stays.
func TestCapPermissionsKeepsTheStricterPosture(t *testing.T) {
	bypass := []string{"--allow-dangerously-skip-permissions", "--dangerously-skip-permissions"}
	auto := []string{"--allow-dangerously-skip-permissions", "--permission-mode", "auto"}
	settings := func(mode string) []string {
		return []string{"--settings", `{"permissions":{"defaultMode":"` + mode + `"}}`}
	}
	for _, tc := range []struct {
		name                     string
		saved, rendered, posture []string
	}{
		{"none, config bypass", nil, bypass, nil},
		{"none, config auto", nil, auto, nil},
		{"none, config none", nil, nil, nil},
		{"bypass, config bypass", bypass, bypass, bypass},
		{"bypass, config auto", bypass, auto, auto},
		{"bypass, config none", bypass, nil, nil},
		{"auto, config bypass", auto, bypass, auto},
		{"auto, config none", auto, nil, nil},
		{"auto alone, config auto", []string{"--permission-mode=auto"}, auto, []string{"--permission-mode", "auto"}},
		{"allowed alone, config bypass", bypass[:1], bypass, bypass[:1]},
		{"allowed alone, config none", bypass[:1], nil, nil},
		{"bypass alone, config bypass", bypass[1:], bypass, bypass},
		{"bypass as a mode, config none", []string{"--permission-mode", "bypassPermissions"}, nil, nil},
		{"plan, config bypass", []string{"--permission-mode", "plan"}, bypass, []string{"--permission-mode", "plan"}},
		{
			"plan over bypass, config none", append(slices.Clone(bypass), "--permission-mode", "plan"), nil,
			[]string{"--permission-mode", "plan"},
		},
		{"edits accepted, config none", []string{"--permission-mode", "acceptEdits"}, nil, []string{"--permission-mode", "acceptEdits"}},
		{"a prompt naming the flag", []string{"--append-system-prompt", bypass[1], "--", bypass[1]}, bypass, nil},
		{
			"none, bypass in the settings", nil, settings("bypassPermissions"),
			append(settings("bypassPermissions"), "--permission-mode", "default"),
		},
		{"settings said bypass, config bypass", settings("bypassPermissions"), bypass, bypass},
		{
			"lists widened since",
			[]string{"--settings", `{"permissions":{"allow":["Read"],"deny":["Bash"]}}`},
			[]string{"--settings", `{"permissions":{"additionalDirectories":["/a"],"allow":["Read","Write"]}}`},
			[]string{"--settings", `{"permissions":{"additionalDirectories":[],"allow":["Read"],"deny":["Bash"]}}`},
		},
		{
			"lists narrowed since",
			[]string{"--settings", `{"permissions":{"allow":["Read","Write"]}}`},
			[]string{"--settings", `{"permissions":{"allow":["Read"],"ask":["Edit"]}}`},
			[]string{"--settings", `{"permissions":{"allow":["Read"],"ask":["Edit"]}}`},
		},
	} {
		rendered := append([]string{"--resume", "id", "--model", "opus"}, tc.rendered...)
		want := append([]string{"--resume", "id", "--model", "opus"}, tc.posture...)
		if got := CapPermissions(tc.saved, rendered); !slices.Equal(got, want) {
			t.Errorf("%s: %q over %q = %q, want %q", tc.name, rendered, tc.saved, got, want)
		}
	}
}
