package doctor

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestHerdrIndicatorsDoctor(t *testing.T) {
	const pid, second = 5000001, 5000002
	const clean = "0 0 doctor: herdr-indicators: ok process enumeration confirms no stale painter\n"
	const stale = "doctor: herdr-indicators: WARN stale executable pids=[5000001] — fix: pfm install --yes\n"
	const repair = " — fix: repair process-table access, then rerun pfm doctor\n"
	const failed = "doctor: herdr-indicators: ERROR herdr indicator "
	uid := uint32(os.Geteuid())
	for _, test := range []struct {
		name string
		edit func(table *mcpTable, painter *mcpProc, fresh gather.FileID)
		want string
	}{
		{name: "stale", want: "1 0 " + stale},
		{name: "current", edit: func(_ *mcpTable, painter *mcpProc, fresh gather.FileID) { painter.image = fresh }, want: clean},
		{name: "absent", edit: func(table *mcpTable, _ *mcpProc, _ gather.FileID) { delete(table.procs, pid) }, want: clean},
		{
			name: "foreign",
			edit: func(_ *mcpTable, painter *mcpProc, _ gather.FileID) { painter.identity.EffectiveUID = uid + 1 },
			want: clean,
		},
		{
			name: "another install",
			edit: func(_ *mcpTable, painter *mcpProc, _ gather.FileID) {
				painter.env = map[string]string{paths.EnvInstallMark: "another-install-mark"}
			},
			want: clean,
		},
		{
			name: "unreadable table",
			edit: func(table *mcpTable, _ *mcpProc, _ gather.FileID) { table.pidsErr = fs.ErrPermission },
			want: "0 1 " + failed + "process check: list processes: permission denied" + repair,
		},
		{
			name: "unreadable pid",
			edit: func(_ *mcpTable, painter *mcpProc, _ gather.FileID) { painter.argvErr = fs.ErrPermission },
			want: "0 1 " + failed + "process check: 1 process(es) of this user could not be read, " +
				"so they may run unstopped: pid 5000001: permission denied" + repair,
		},
		{
			name: "unreadable image",
			edit: func(_ *mcpTable, painter *mcpProc, _ gather.FileID) { painter.imageErr = fs.ErrPermission },
			want: "0 1 " + failed + "pid 5000001 executable identity: permission denied" + repair,
		},
		{
			name: "stale beside unreadable",
			edit: func(table *mcpTable, painter *mcpProc, _ gather.FileID) {
				other := *painter
				other.imageErr = fs.ErrPermission
				table.procs[second] = other
			},
			want: "1 1 " + stale + failed + "pid 5000002 executable identity: permission denied" + repair,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime, fresh, old := newMCPServeDoctorFixture(t)
			painter := mcpProc{
				argv:     []string{"pfm", "internal", "herdr-indicators"},
				image:    old,
				env:      map[string]string{paths.EnvInstallMark: paths.InstallMark(runtime.Paths.Home)},
				identity: gather.ProcessIdentity{EffectiveUID: uid},
			}
			table := &mcpTable{procs: map[int]mcpProc{}, reads: map[int]int{}}
			table.procs[pid] = painter
			if test.edit != nil {
				test.edit(table, &painter, fresh)
				// the edit changed the copy of the painter: store it back
				if _, running := table.procs[pid]; running {
					table.procs[pid] = painter
				}
			}
			var output bytes.Buffer
			warnings, failures := printHerdrIndicatorsDoctor(&output, runtime.Paths.Home, mcpIdentityTable{table})
			if got := fmt.Sprintf("%d %d %s", warnings, failures, output.String()); got != test.want {
				t.Errorf("counts and output = %q, want %q", got, test.want)
			}
		})
	}
}
