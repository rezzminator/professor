package restart

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

type indicatorKernel struct {
	*fakeKernel
	images     map[int]gather.FileID
	envs       map[int]map[string]string
	imageErr   error
	envErr     error
	imageReads int
	reexec     bool
	recycle    bool
	goneAfter  int
	home       string
	handedOver map[int]bool
}

func (k *indicatorKernel) Image(pid int) (gather.FileID, error) {
	k.imageReads++
	image := k.images[pid]
	if k.reexec && k.imageReads > 1 {
		image.Inode++
	}
	if k.goneAfter > 0 && k.imageReads > k.goneAfter {
		return gather.FileID{}, fs.ErrNotExist
	}
	return image, k.imageErr
}

// Open notes whether the painter about to be signaled holds its hand-over mark.
func (k *indicatorKernel) Open(pid int) (gather.Handle, error) {
	marks, err := filepath.Glob(k.handOvers(pid))
	if err != nil {
		return nil, err
	}
	k.handedOver[pid] = len(marks) == 1
	return k.fakeKernel.Open(pid)
}

func (k *indicatorKernel) handOvers(pid int) string {
	return filepath.Join(paths.HerdrLockDir(k.home), fmt.Sprintf("indicators-*.handover-%d", pid))
}

func (k *indicatorKernel) Environ(pid int) (map[string]string, error) {
	if k.recycle {
		p := k.procs[pid]
		p.Start++
		k.procs[pid] = p
	}
	return k.envs[pid], k.envErr
}

func TestConvergeHerdrIndicators(t *testing.T) {
	for _, name := range []string{
		"stale", "current", "foreign", "another install", "absent", "duplicate socket", "two sockets",
		"list error", "unreadable", "image error", "environment error", "missing socket", "zero start",
		"reexec", "recycled pid", "start error", "stop error", "extra args", "gone image", "missing binary",
		"exits before signal", "missing home", "unwritable home", "stop error on one of two", "start error on two sockets",
	} {
		t.Run(name, func(t *testing.T) {
			binary := filepath.Join(t.TempDir(), "pfm")
			if err := os.WriteFile(binary, []byte("installed"), 0o600); err != nil {
				t.Fatal(err)
			}
			installed, err := gather.FileIDOf(binary)
			if err != nil {
				t.Fatal(err)
			}
			stale := installed
			stale.Inode++
			home := t.TempDir()
			proc := process{PID: 40, Start: 5, Argv: []string{"pfm", "internal", "herdr-indicators"}}
			k := &indicatorKernel{
				fakeKernel: newKernel(proc),
				images:     map[int]gather.FileID{40: stale},
				home:       home,
				handedOver: map[int]bool{},
				envs: map[int]map[string]string{
					40: {
						"HERDR_SOCKET_PATH": "/fixture/one.sock", "HOME": home,
						paths.EnvInstallMark: testInstallMark,
					},
				},
			}
			wantStarts, wantStops, wantErr, wantDetail := 1, 1, "", ""
			startsDespiteErr := 0
			second := func(socket string) {
				other := proc
				other.PID = 41
				k.procs[41] = other
				k.images[41] = stale
				k.envs[41] = map[string]string{
					"HERDR_SOCKET_PATH":  socket,
					"HOME":               home,
					paths.EnvInstallMark: testInstallMark,
				}
			}
			const unreadNote = "Herdr indicator process enumeration found no stale painter among those it could " +
				"read; could not read 1 painter(s), left running: "
			const identity = "herdr indicator pid 40 executable identity: "
			switch name {
			case "current":
				k.images[40] = installed
				wantStarts, wantStops = 0, 0
			case "foreign":
				k.foreign[40] = true
				wantStarts, wantStops = 0, 0
			case "another install":
				k.envs[40][paths.EnvInstallMark] = "another-install-mark"
				wantStarts, wantStops = 0, 0
			case "absent":
				delete(k.procs, 40)
				wantStarts, wantStops = 0, 0
			case "duplicate socket", "two sockets":
				second("/fixture/one.sock")
				wantStops = 2
				if name == "two sockets" {
					k.envs[41]["HERDR_SOCKET_PATH"] = "/fixture/two.sock"
					wantStarts = 2
				}
			case "stop error on one of two":
				second("/fixture/two.sock")
				k.unkillable[40], k.stubborn[40] = true, true
				wantErr, startsDespiteErr = "still runs", 1
			case "start error on two sockets":
				second("/fixture/two.sock")
				wantErr, startsDespiteErr = "start Herdr indicator for socket /fixture/two.sock", 2
			case "list error":
				k.listErr = fs.ErrPermission
				wantErr = "list processes"
			case "unreadable":
				k.unreadable[40] = true
				wantErr = "could not be read"
			case "image error":
				k.imageErr = fs.ErrPermission
				wantStarts, wantStops, wantDetail = 0, 0, unreadNote+identity+fs.ErrPermission.Error()
			case "environment error":
				k.envErr = fs.ErrPermission
				wantStarts, wantStops, wantDetail = 0, 0, unreadNote+
					"herdr indicator: pid 40 install ownership: "+
					"read pid 40 environment for its install mark: permission denied"
			case "missing socket":
				delete(k.envs[40], "HERDR_SOCKET_PATH")
				wantErr = "HERDR_SOCKET_PATH"
			case "zero start":
				proc.Start = 0
				k.procs[40] = proc
				wantErr = "start identity unavailable"
			case "reexec":
				k.reexec = true
				wantErr = "executable changed before signal"
			case "recycled pid":
				k.recycle = true
				wantErr = "identity changed while reading environment"
			case "start error":
				wantErr, startsDespiteErr = "start Herdr indicator", 1
			case "stop error":
				k.unkillable[40], k.stubborn[40] = true, true
				wantErr = "still runs"
			case "missing home":
				delete(k.envs[40], "HOME")
				wantErr = "nonabsolute HOME"
			case "unwritable home":
				if err := os.WriteFile(filepath.Join(home, ".local"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				wantErr = "create lock directory"
			case "extra args":
				proc.Argv = append(proc.Argv, "extra")
				k.procs[40] = proc
				wantStarts, wantStops = 0, 0
			case "gone image":
				k.imageErr = fs.ErrNotExist
				wantStarts, wantStops, wantDetail = 0, 0, unreadNote+identity+fs.ErrNotExist.Error()
			case "missing binary":
				binary += ".absent"
				wantErr = "installed binary"
			case "exits before signal":
				k.goneAfter = 1
				wantStops = 0
			}
			runner := &deps.FakeRunner{}
			var startErr error
			if strings.HasPrefix(name, "start error") {
				startErr = errors.New("spawn refused")
			}
			runner.ScriptStart([]string{binary}, 99, nil, startErr)
			dependencies := Deps{
				Procs: k, Kernel: k, Probe: k.probe, Clock: newTickClock(), Runner: runner, Executable: binary,
				Install: gather.Install{Mark: testInstallMark, Binary: binary},
			}
			detail, replaced, err := ConvergeHerdrIndicators(context.Background(), dependencies)
			// The mark is withdrawn however the stop ended.
			if name != "unwritable home" {
				for _, pid := range []int{40, 41} {
					if marks, globErr := filepath.Glob(k.handOvers(pid)); globErr != nil || len(marks) != 0 {
						t.Fatalf("hand-over marks left = %v (%v)", marks, globErr)
					}
				}
			}
			for pid, held := range k.handedOver {
				if !held {
					t.Fatalf("pid %d was signaled without its hand-over mark", pid)
				}
			}
			if wantStops > 0 && wantErr == "" && len(k.handedOver) != wantStops {
				t.Fatalf("hand-overs = %v, want %d", k.handedOver, wantStops)
			}
			if wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), wantErr) {
					t.Fatalf("error = %v, want %s", err, wantErr)
				}
				if len(runner.Starts()) != startsDespiteErr {
					t.Fatalf("starts despite the error = %v, want %d", runner.Starts(), startsDespiteErr)
				}
				stopTried := strings.HasPrefix(name, "start error") || strings.HasPrefix(name, "stop error")
				if !stopTried && len(k.sent()) != 0 {
					t.Fatalf("signalled before preflight: %v", k.sent())
				}
				return
			}
			if err != nil {
				t.Fatalf("converge: %v", err)
			}
			if wantDetail != "" && detail != wantDetail {
				t.Fatalf("detail = %q, want %q", detail, wantDetail)
			}
			if len(k.sent()) != wantStops || len(runner.Starts()) != wantStarts || replaced != (wantStarts > 0) {
				t.Fatalf("signals=%v starts=%v detail=%s replaced=%v", k.sent(), runner.Starts(), detail, replaced)
			}
			for _, start := range runner.Starts() {
				if !slices.Equal(start.Argv, []string{binary, "internal", "herdr-indicators"}) || !start.Opts.Detach ||
					start.Opts.Stdin != nil || start.Opts.Stdout != nil || start.Opts.Stderr != nil {
					t.Fatalf("start = %+v", start)
				}
				if name == "stale" {
					want := []string{
						"HERDR_SOCKET_PATH=/fixture/one.sock", "HOME=" + home,
						paths.EnvInstallMark + "=" + testInstallMark,
					}
					if !slices.Equal(start.Opts.Env, want) {
						t.Fatalf("replacement environment = %q, want %q", start.Opts.Env, want)
					}
				}
			}
		})
	}
}
