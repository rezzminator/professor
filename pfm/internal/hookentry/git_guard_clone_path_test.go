package hookentry

import "testing"

func TestGitGuardCloneName(t *testing.T) {
	for _, test := range []struct {
		source string
		bare   bool
		want   string
	}{
		{source: "https://github.com/x/y.git", want: "y"},
		{source: "https://github.com/x/y/", want: "y"},
		{source: "/srv/y/.git", want: "y"},
		{source: "git@h:y.git", want: "y"},
		{source: "ssh://h:22", want: "h"},
		{source: "/srv/y.bundle", want: "y"},
		{source: "https://h/y", bare: true, want: "y.git"},
		{source: "/", want: ""},
		{source: "/", bare: true, want: ""},
	} {
		if got := gitGuardCloneName(test.source, test.bare); got != test.want {
			t.Errorf("gitGuardCloneName(%q, %v) = %q, want %q", test.source, test.bare, got, test.want)
		}
	}
}
