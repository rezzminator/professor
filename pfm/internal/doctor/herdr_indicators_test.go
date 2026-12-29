package doctor

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// painterProc is one fixture process: what each probe of it answers.
type painterProc struct {
	argv     []string
	argvErr  error
	env      map[string]string
	image    gather.FileID
	imageErr error
	identity gather.ProcessIdentity
}

type painterTable struct {
	procs   map[int]painterProc
	pidsErr error
}

func (table *painterTable) PIDs() ([]int, error) {
	return slices.Sorted(maps.Keys(table.procs)), table.pidsErr
}

func (table *painterTable) Cmdline(pid int) ([]string, error) {
	return table.procs[pid].argv, table.procs[pid].argvErr
}

func (table *painterTable) Environ(pid int) (map[string]string, error) {
	return table.procs[pid].env, nil
}

func (*painterTable) FDLinks(int) ([]gather.FDLink, error) { return nil, nil }

func (*painterTable) Stat(int) (gather.ProcStat, error) { return gather.ProcStat{}, nil }

func (table *painterTable) Image(pid int) (gather.FileID, error) {
	return table.procs[pid].image, table.procs[pid].imageErr
}

func (table *painterTable) ProcessIdentity(pid int) (gather.ProcessIdentity, error) {
	return table.procs[pid].identity, nil
}

func TestHerdrIndicatorsDoctor(t *testing.T) {
	// Above any kernel's pid ceiling, so neither is ever the test binary's own pid, which the scan skips.
	const pid, second = 5000001, 5000002
	const clean = "0 0 doctor: herdr-indicators: ok process enumeration confirms no stale painter\n"
	const stale = "doctor: herdr-indicators: WARN stale executable pids=[5000001] — fix: pfm install --yes\n"
	const repair = " — fix: repair process-table access, then rerun pfm doctor\n"
	const failed = "doctor: herdr-indicators: ERROR herdr indicator "
	uid := uint32(os.Geteuid())
	for _, test := range []struct {
		name string
		edit func(table *painterTable, painter *painterProc, fresh gather.FileID)
		want string
	}{
		{name: "stale", want: "1 0 " + stale},
		{name: "current", edit: func(_ *painterTable, painter *painterProc, fresh gather.FileID) { painter.image = fresh }, want: clean},
		{name: "absent", edit: func(table *painterTable, _ *painterProc, _ gather.FileID) { delete(table.procs, pid) }, want: clean},
		{
			name: "foreign",
			edit: func(_ *painterTable, painter *painterProc, _ gather.FileID) { painter.identity.EffectiveUID = uid + 1 },
			want: clean,
		},
		{
			name: "another install",
			edit: func(_ *painterTable, painter *painterProc, _ gather.FileID) {
				painter.env = map[string]string{paths.EnvInstallMark: "another-install-mark"}
			},
			want: clean,
		},
		{
			name: "unreadable table",
			edit: func(table *painterTable, _ *painterProc, _ gather.FileID) { table.pidsErr = fs.ErrPermission },
			want: "0 1 " + failed + "process check: list processes: permission denied" + repair,
		},
		{
			name: "unreadable pid",
			edit: func(_ *painterTable, painter *painterProc, _ gather.FileID) { painter.argvErr = fs.ErrPermission },
			want: "0 1 " + failed + "process check: 1 process(es) of this user could not be read, " +
				"so they may run unstopped: pid 5000001: permission denied" + repair,
		},
		{
			name: "unreadable image",
			edit: func(_ *painterTable, painter *painterProc, _ gather.FileID) { painter.imageErr = fs.ErrPermission },
			want: "0 1 " + failed + "pid 5000001 executable identity: permission denied" + repair,
		},
		{
			name: "stale beside unreadable",
			edit: func(table *painterTable, painter *painterProc, _ gather.FileID) {
				other := *painter
				other.imageErr = fs.ErrPermission
				table.procs[second] = other
			},
			want: "1 1 " + stale + failed + "pid 5000002 executable identity: permission denied" + repair,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			binary := filepath.Join(home, ".local", "bin", "pfm")
			writeFile(t, binary, "fixture")
			fresh := mustValue(gather.FileIDOf(binary))(t)
			old := fresh
			old.Inode++
			painter := painterProc{
				argv:     []string{"pfm", "internal", "herdr-indicators"},
				image:    old,
				env:      map[string]string{paths.EnvInstallMark: paths.InstallMark(home)},
				identity: gather.ProcessIdentity{EffectiveUID: uid},
			}
			table := &painterTable{procs: map[int]painterProc{}}
			table.procs[pid] = painter
			if test.edit != nil {
				test.edit(table, &painter, fresh)
				// the edit changed the copy of the painter: store it back
				if _, running := table.procs[pid]; running {
					table.procs[pid] = painter
				}
			}
			var output bytes.Buffer
			warnings, failures := printHerdrIndicatorsDoctor(&output, home, table)
			if got := fmt.Sprintf("%d %d %s", warnings, failures, output.String()); got != test.want {
				t.Errorf("counts and output = %q, want %q", got, test.want)
			}
		})
	}
}
