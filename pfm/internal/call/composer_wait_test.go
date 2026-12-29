package call

import "testing"

// A composer row is drawn once the input prompt shows; a startup splash draws none.
func TestComposerRowShown(t *testing.T) {
	for capture, want := range map[string]bool{"› ": true, "❯ draft": true, "starting up": false, "": false} {
		if got := ComposerRowShown(capture); got != want {
			t.Fatalf("ComposerRowShown(%q) = %v, want %v", capture, got, want)
		}
	}
}
