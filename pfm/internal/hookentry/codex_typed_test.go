package hookentry

import (
	"slices"
	"testing"
)

// Words that open no Codex chat run Codex in the terminal they were typed in.
func TestCxRunsWhatOpensNoChatInPlace(t *testing.T) {
	for _, words := range [][]string{{"login"}, {"exec", "say hi"}, {"--version"}} {
		rig := typeIn(t, nil)
		if code := rig.codex(words...); code != 0 || len(rig.ran) < len(words) || rig.ran[0] != "/opt/codex" ||
			!slices.Equal(rig.ran[len(rig.ran)-len(words):], words) || len(rig.fake.Calls()) != 0 {
			t.Errorf("cx %q = %d %q, became %q", words, code, rig.stderr.String(), rig.ran)
		}
	}
}
