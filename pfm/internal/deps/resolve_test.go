package deps

import (
	"errors"
	"io/fs"
	"os/exec"
	"testing"
)

// LookPathIn searches the PATH it is given, never this process's: the first
// absolute entry holding name wins, a relative or empty entry is passed over.
func TestLookPathInSearchesTheGivenPATHInOrder(t *testing.T) {
	runner := &FakeRunner{}
	runner.ScriptLookPath("/opt/homebrew/bin/bash", "/opt/homebrew/bin/bash", nil)
	runner.ScriptLookPath("/bin/bash", "/bin/bash", nil)
	runner.ScriptLookPath("bin/bash", "bin/bash", nil)
	runner.ScriptLookPath("bash", "/process/bin/bash", nil)
	for _, test := range []struct{ name, pathList, want string }{
		{name: "login folder ahead", pathList: "/usr/bin:/opt/homebrew/bin:/bin", want: "/opt/homebrew/bin/bash"},
		{name: "launch folder ahead", pathList: "/bin:/opt/homebrew/bin", want: "/bin/bash"},
		{name: "relative and empty entries skipped", pathList: "bin::/bin", want: "/bin/bash"},
		{name: "found nowhere", pathList: "/usr/bin:bin"},
		{name: "empty PATH", pathList: ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := LookPathIn(runner, "bash", test.pathList)
			if test.want == "" {
				if got != "" || !errors.Is(err, exec.ErrNotFound) ||
					err.Error() != `exec: "bash": executable file not found in $PATH` {
					t.Fatalf("LookPathIn(%q) = %q, %v; want not found", test.pathList, got, err)
				}
				return
			}
			if got != test.want || err != nil {
				t.Fatalf("LookPathIn(%q) = %q, %v; want %q", test.pathList, got, err, test.want)
			}
		})
	}
	// A name present but not executable is reported as such, not as missing, unless a later folder holds it.
	denied := &exec.Error{Name: "/denied/bin/bash", Err: fs.ErrPermission}
	runner.ScriptLookPath("/denied/bin/bash", "", denied)
	if got, err := LookPathIn(runner, "bash", "/denied/bin:/usr/bin"); got != "" || err != denied {
		t.Fatalf("LookPathIn(denied only) = %q, %v; want %v", got, err, denied)
	}
	if got, err := LookPathIn(runner, "bash", "/denied/bin:/bin"); got != "/bin/bash" || err != nil {
		t.Fatalf("LookPathIn(denied, then found) = %q, %v; want /bin/bash", got, err)
	}
}
