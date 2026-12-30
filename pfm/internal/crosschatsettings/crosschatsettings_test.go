package crosschatsettings

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.Run(m)) }

// pfm's accounts and launchers go into the file and out of it, what its user wrote staying; a second sync, and one
// over a file pfm cannot read, change nothing.
func TestPartSync(t *testing.T) {
	machine := pfmconfig.Config{
		Accounts:      []pfmconfig.Account{{ID: 1, ConfigDir: "/h/.cc/1"}, {ID: 2, ConfigDir: "/h/.cc/2"}},
		CodexAccounts: []pfmconfig.CodexAccount{{ID: 1, Home: "/h/.codex"}},
	}
	const whole = `{
  "engines": {
    "claude": {
      "bin": "/h/state/seat-engine-claude",
      "default": "2",
      "homes": {
        "1": "/h/.cc/1",
        "2": "/h/.cc/2"
      }
    },
    "codex": {
      "bin": "/h/state/seat-engine-codex",
      "default": "1",
      "homes": {
        "1": "/h/.codex"
      }
    }
  }
}
`
	const mixed = `{"engines":{"claude":{"bin":"~/bin/mine","default":"work","homes":{"9":"/gone","work":"/w"}}},"other":1}`
	for _, test := range []struct {
		name, file, want string // "" is no file
		remove           bool
		wantErr          string // {file} for its path
	}{
		{name: "no file", want: whole},
		{name: "an empty file", file: "\n", want: whole},
		{name: "as pfm wrote it, in its user's spacing", file: strings.ReplaceAll(whole, "  ", " "), want: strings.ReplaceAll(whole, "  ", " ")},
		{
			name: "an account gone, a launcher of an older state directory",
			file: `{"engines":{"claude":{"bin":"/old/seat-engine-claude","default":"3","homes":{"3":"/x"}},"opencode":{"bin":"/old/seat-engine-opencode"}}}`,
			want: whole,
		},
		{
			name: "a home, a default and a launcher of the user's", file: mixed,
			want: `{
  "engines": {
    "claude": {
      "bin": "~/bin/mine",
      "default": "work",
      "homes": {
        "1": "/h/.cc/1",
        "2": "/h/.cc/2",
        "work": "/w"
      }
    },
    "codex": {
      "bin": "/h/state/seat-engine-codex",
      "default": "1",
      "homes": {
        "1": "/h/.codex"
      }
    }
  },
  "other": 1
}
`,
		},
		{name: "removed, nothing else in it", file: whole, remove: true},
		{name: "removed, no file", remove: true},
		{
			name: "removed beside the user's", file: mixed, remove: true,
			want: `{
  "engines": {
    "claude": {
      "bin": "~/bin/mine",
      "default": "work",
      "homes": {
        "work": "/w"
      }
    }
  },
  "other": 1
}
`,
		},
		{
			name: "not JSON", file: "{", want: "{",
			wantErr: "crosschat's settings {file} are not JSON pfm can add to: unexpected end of JSON input",
		},
		{
			name: "homes that are a list", file: `{"engines":{"claude":{"homes":[]}}}`, want: `{"engines":{"claude":{"homes":[]}}}`,
			wantErr: "crosschat's settings {file}: engines.claude.homes is not an object",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			part := PartOf(&paths.MapEnv{Values: map[string]string{"XDG_CONFIG_HOME": root}},
				paths.Values{Home: "/h", StateDB: "/h/state/pfm.db"}, machine, 2)
			file := filepath.Join(root, "crosschat", "settings.json")
			if part.Path != file {
				t.Fatalf("the settings are at %s, want %s", part.Path, file)
			}
			if test.remove {
				part = part.Without()
			}
			if test.file != "" {
				if err := atomicfile.Write(file, []byte(test.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for _, wantChanged := range []bool{test.file != test.want, false} {
				changed, err := part.Sync()
				message := ""
				if err != nil {
					message = strings.ReplaceAll(err.Error(), file, "{file}")
				}
				if message != test.wantErr || changed != wantChanged {
					t.Fatalf("Sync() = %v, %q; want %v, %q", changed, message, wantChanged, test.wantErr)
				}
				got, err := os.ReadFile(file)
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					t.Fatal(err)
				}
				if string(got) != test.want {
					t.Fatalf("the file holds %s\nwant %s", got, test.want)
				}
			}
		})
	}
}

// omp takes a home and a launcher as every engine with accounts does, and nothing else of pfm's.
func TestPartSyncWritesOMPsHomeAndLauncher(t *testing.T) {
	const omp = `{
  "engines": {
    "omp": {
      "bin": "/h/state/seat-engine-omp",
      "default": "1",
      "homes": {
        "1": "/h/.omp/agent"
      }
    }
  }
}
`
	machine := pfmconfig.Config{OMPAccounts: []pfmconfig.OMPAccount{{ID: 1, Home: "/h/.omp/agent"}}}
	part := PartOf(&paths.MapEnv{Values: map[string]string{"XDG_CONFIG_HOME": t.TempDir()}},
		paths.Values{Home: "/h", StateDB: "/h/state/pfm.db"}, machine, 2)
	if changed, err := part.Sync(); err != nil || !changed {
		t.Fatalf("Sync() = %v, %v", changed, err)
	}
	if got, err := os.ReadFile(part.Path); err != nil || string(got) != omp {
		t.Fatalf("the file holds %s, %v\nwant %s", got, err, omp)
	}
	if launchers := part.Launchers(); len(launchers) != 1 || launchers["omp"] != "/h/state/seat-engine-omp" {
		t.Errorf("Launchers() = %v, want omp's alone", launchers)
	}
}

// A linked file keeps its link when nothing of its user's is left, a `null` file takes pfm's part, and a number
// too big for a float stays as written.
func TestPartSyncKeepsWhatItsUserOwns(t *testing.T) {
	machine := pfmconfig.Config{Accounts: []pfmconfig.Account{{ID: 1, ConfigDir: "/h/.cc/1"}}}
	directory := t.TempDir()
	env := &paths.MapEnv{Values: map[string]string{"XDG_CONFIG_HOME": directory}}
	part := PartOf(env, paths.Values{Home: "/h", StateDB: "/h/state/pfm.db"}, machine, 1)
	write := func(path, content string) {
		t.Helper()
		if err := atomicfile.Write(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	for _, content := range []string{"null\n", `{"mine":12345678901234567890}`} {
		write(part.Path, content)
		if changed, err := part.Sync(); err != nil || !changed {
			t.Fatalf("Sync() over %q = %t, %v", content, changed, err)
		}
		got := read(part.Path)
		if !strings.Contains(got, `"bin": "/h/state/seat-engine-claude"`) ||
			strings.Contains(content, "mine") && !strings.Contains(got, `"mine": 12345678901234567890`) {
			t.Fatalf("Sync() over %q wrote %s", content, got)
		}
	}
	target := filepath.Join(directory, "kept.json")
	write(target, "{}\n")
	if err := os.Remove(part.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, part.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := part.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, err := part.Without().Sync(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(part.Path)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("the link after removal = %v, %v; want it kept", info, err)
	}
	if got := read(target); got != "{}\n" {
		t.Fatalf("the linked file after removal = %q, want an empty document", got)
	}
}
