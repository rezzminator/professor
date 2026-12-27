//go:build linux

package gather

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinuxProcFSProcessIdentity(t *testing.T) {
	status := func(state, threads string) string {
		text := "Name:\tpfm\nUid:\t1000\t1200\t1300\t1400\n"
		if state != "" {
			text += "State:\t" + state + "\n"
		}
		if threads != "" {
			text += "Threads:\t" + threads + "\n"
		}
		return text
	}
	released := status("X (dead)", "0")
	// lastLook is released until the last read the bound allows.
	lastLook := make([]string, 99, 100)
	for index := range lastLook {
		lastLook[index] = released
	}
	lastLook = append(lastLook, status("S (sleeping)", "1"))
	const failed = "read process identity for pid 42 from {status}: "
	for _, row := range []struct {
		name   string
		reads  []string // what each look at the file finds, the last one from then on; "" is no process
		zombie bool
		looks  int
		err    string
	}{
		{"no state line", []string{status("", "1")}, false, 1, ""},
		{"running", []string{status("S (sleeping)", "1")}, false, 1, ""},
		{"unknown state", []string{status("? (unknown)", "1")}, false, 1, ""},
		{"ended, not reaped", []string{status("Z (zombie)", "1")}, true, 1, ""},
		{"ended, being reaped", []string{status("X (dead)", "1")}, true, 1, ""},
		{"first thread ended, one more runs", []string{status("Z (zombie)", "2")}, false, 1, ""},
		{"let go while others run", []string{status("X (dead)", "2")}, false, 1, ""},
		{"handed to the thread that runs the next program", []string{released, status("R (running)", "1")}, false, 2, ""},
		{"settles on the last look", lastLook, false, 100, ""},
		{"reaped under the read", []string{released, ""}, false, 2, failed + "file does not exist"},
		{"never settles", []string{released}, false, 100, failed + "no thread in 100 reads"},
		{"ended, no thread count", []string{status("Z (zombie)", "")}, false, 1, failed + "missing Threads field"},
		{
			"malformed thread count",
			[]string{status("Z (zombie)", "two")},
			false, 1,
			"parse thread count for pid 42 from {status}: strconv.Atoi: parsing \"two\": invalid syntax",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			statusPath := filepath.Join("jail", "42", "status")
			looks := 0
			proc := linuxProcFS{RealProcFS: RealProcFS{Root: "jail"}, readStatus: func(path string) ([]byte, error) {
				if path != statusPath {
					t.Fatalf("read %s, want %s", path, statusPath)
				}
				text := row.reads[min(looks, len(row.reads)-1)]
				looks++
				if text == "" {
					return nil, os.ErrNotExist
				}
				return []byte(text), nil
			}}
			identity, err := proc.ProcessIdentity(42)
			gotErr := ""
			if err != nil {
				gotErr = strings.ReplaceAll(err.Error(), statusPath, "{status}")
			}
			want := ProcessIdentity{}
			if row.err == "" {
				want = ProcessIdentity{Zombie: row.zombie, EffectiveUID: 1200, Command: "pfm"}
			}
			if identity != want || gotErr != row.err || looks != row.looks {
				t.Errorf("ProcessIdentity(42) = %+v, %q after %d reads; want %+v, %q after %d",
					identity, gotErr, looks, want, row.err, row.looks)
			}
		})
	}
}

func TestLinuxProcFSProcessIdentityErrorsNameTheirField(t *testing.T) {
	for _, test := range []struct{ name, status, want string }{
		{"missing name", "Uid:\t1000\t1200\t1300\t1400\n", "read process identity for pid 43 from {status}: missing Name field"},
		{"missing uid", "Name:\tpfm\n", "read process identity for pid 43 from {status}: missing Uid field"},
		{"short uid", "Name:\tpfm\nUid:\t1000\n", "parse effective uid for pid 43 from {status}: malformed Uid field"},
		{"invalid uid", "Name:\tpfm\nUid:\t1000\tnope\n", "parse effective uid for pid 43 from {status}: strconv.ParseUint: parsing \"nope\": invalid syntax"},
		{"unreadable status", "", "read process identity for pid 43 from {status}: open {status}: no such file or directory"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			statusPath := filepath.Join(root, "43", "status")
			if test.status != "" {
				if err := os.MkdirAll(filepath.Dir(statusPath), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(statusPath, []byte(test.status), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, err := (linuxProcFS{RealProcFS: RealProcFS{Root: root}}).ProcessIdentity(43)
			if got := strings.ReplaceAll(fmt.Sprint(err), statusPath, "{status}"); got != test.want {
				t.Fatalf("ProcessIdentity(43) error = %q, want %q", got, test.want)
			}
		})
	}
}

func TestNewProcFSGivesIdentityOnlyToNativeLinuxRoot(t *testing.T) {
	if _, ok := NewProcFS("").(ProcIdentity); !ok {
		t.Fatal("NewProcFS with native default does not expose process identity")
	}
	if _, ok := NewProcFS("/proc").(ProcIdentity); !ok {
		t.Fatal("NewProcFS(/proc) does not expose native process identity")
	}
	fixtureRoot := t.TempDir()
	if _, ok := NewProcFS(fixtureRoot).(ProcIdentity); ok {
		t.Fatal("fixture proc root unexpectedly requires native process identity metadata")
	}
	if _, ok := NewProcFS(fixtureRoot).(ProcStart); ok {
		t.Fatal("fixture proc root exposes a start clock its ticks do not count from")
	}
}
