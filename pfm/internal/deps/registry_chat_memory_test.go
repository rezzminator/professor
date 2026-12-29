package deps

import "testing"

// The memory limit's commands are systemd's: registered, optional, and asked for on no other system.
func TestChatMemoryCommandsAreLinuxAlone(t *testing.T) {
	for _, name := range []string{"busctl", "loginctl"} {
		found := false
		for _, entry := range Registry() {
			if entry.Name != name {
				continue
			}
			found = true
			version, err := entry.Parse("systemd 259 (259.1-1)\n+PAM +AUDIT\n")
			if entry.Required || !entry.AppliesTo("linux") || entry.AppliesTo("darwin") || err != nil ||
				version != "259" {
				t.Errorf("%s: required %t, linux %t, darwin %t, version %q, %v", name, entry.Required,
					entry.AppliesTo("linux"), entry.AppliesTo("darwin"), version, err)
			}
		}
		if !found {
			t.Errorf("%s is not in the registry", name)
		}
	}
}

// With the limit off no probe runs them, and no install records them as what may appear.
func TestChatMemoryCommandsAreAskedForOnlyWithALimit(t *testing.T) {
	names := func(entries []Entry) (found []string) {
		for _, entry := range entries {
			if entry.Name == "busctl" || entry.Name == "loginctl" {
				found = append(found, entry.Name)
			}
		}
		return found
	}
	if got := names(Registry(Options{OmitChatMemory: true})); len(got) != 0 {
		t.Errorf("registry with the limit off holds %q", got)
	}
	if got := names(OptionalCommands()); len(got) != 0 {
		t.Errorf("optional commands hold %q", got)
	}
	if got := names(Registry(Options{})); len(got) != 2 {
		t.Errorf("registry with a limit holds %q, want both", got)
	}
}
