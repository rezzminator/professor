package headless

import (
	"errors"
	"path"
	"testing"
)

func TestClassifyTargetTellsAGlobFromASeatName(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		target string
		glob   bool
		err    error
	}{
		{"", false, nil},
		{"builder", false, nil},
		{"build*", true, nil},
		{"b?ild", true, nil},
		{"[ab]", true, nil},
		{"[ab", true, path.ErrBadPattern},
	} {
		if glob, err := ClassifyTarget(test.target); glob != test.glob || !errors.Is(err, test.err) {
			t.Errorf("ClassifyTarget(%q) = %v, %v; want %v, %v", test.target, glob, err, test.glob, test.err)
		}
	}
}

func TestErrorLineStaysOneLine(t *testing.T) {
	t.Parallel()
	got := ErrorLine("w1", errors.New("read the\n  listing:\tbroken"))
	if want := "ERROR w1 read the listing: broken"; got != want {
		t.Fatalf("ErrorLine = %q, want %q", got, want)
	}
}
