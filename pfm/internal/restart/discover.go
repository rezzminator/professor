package restart

import (
	"context"
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// Deps is every host door discovery and the steps it plans go through; a test
// fills each with a fake.
type Deps struct {
	Runner deps.Runner
	Procs  gather.ProcFS
	// Kernel opens a process for the signal door; Probe asks only whether a
	// pid exists (signal 0).
	Kernel gather.Kernel
	Probe  gather.Probe
	// Install is the install whose launched processes the restart may stop:
	// a pfm, helper or painter of another install (a test jail, another
	// checkout's build) is never one of them.
	Install  gather.Install
	Clock    clock.Clock
	Fleet    Fleet
	Services ServiceManager
	// Self is this process's pid; Spare are pids never stopped (the front
	// that launched this worker, which ends with its own chat).
	Self  int
	Spare []int
	// EffectiveUID is this process's user: a process table row of another
	// user that cannot be read is none of the restart's.
	EffectiveUID uint32
	// Executable is the installed pfm, whose name and file tell its processes.
	Executable  string
	HerdrBinary string
	// LaunchedFrom is the address of the chat that typed the restart; it ends
	// last of the chats.
	LaunchedFrom chatAddress
	// DryRun marks a plan only printed: no worker runs it.
	DryRun bool
	// NoRestore ends every chat, none brought back; otherwise a chat in a
	// Herdr pane is left for the Herdr server stop and comes back with
	// Herdr's restore. ResumeOnRestore reads Herdr's resume_agents_on_restore.
	NoRestore       bool
	ResumeOnRestore func() (bool, error)
	// LogDir holds the logs of the processes the restart starts detached.
	LogDir string
	// Env is the environment of every process the restart starts.
	Env []string
}

// door is the signal door over these dependencies: every stop re-identifies
// its process through it right before each signal.
func (dependencies Deps) door() gather.Door {
	return gather.Door{
		Procs:  dependencies.Procs,
		Kernel: dependencies.Kernel,
		Clock:  dependencies.Clock,
		UID:    dependencies.EffectiveUID,
		Self:   dependencies.Self,
	}
}

// discoverer builds one plan.
type discoverer struct {
	deps    Deps
	plan    Plan
	claimed map[int]bool
	herdr   *herdrLook
	resume  *string
	// herdrStarted is how the Herdr server start went, read by each chat's start.
	herdrStarted herdrStarted
}

func (finder *discoverer) found(family, detail string) {
	finder.plan.Findings = append(finder.plan.Findings, Finding{Family: family, Detail: detail})
}

func (finder *discoverer) failed(family string, err error) {
	finder.plan.Findings = append(finder.plan.Findings, Finding{Family: family, Err: err})
}

// BuildPlan finds everything the restart stops and starts, in stop order, each
// unit's state read once, before anything stops. It only reads: the fleet
// scan, the process table, the service managers' state, `herdr status`,
// `docker ps` and `docker inspect`.
func BuildPlan(ctx context.Context, dependencies Deps) Plan {
	finder := &discoverer{deps: dependencies, claimed: map[int]bool{}, plan: Plan{Restore: !dependencies.NoRestore}}
	finder.findChats(ctx)
	table, tableErr := finder.readTable()
	if tableErr != nil {
		finder.failed(FamilyHelpers, tableErr)
	} else {
		finder.findHelpers(table)
	}
	finder.findHerdr(ctx, table, tableErr)
	finder.findServices(ctx)
	if tableErr != nil {
		finder.failed(FamilyPFM, tableErr)
	} else {
		finder.findPFM(table)
	}
	finder.plan.Last = fmt.Sprintf(
		"this restart worker, pid %d, detached from every chat — exits after the start phase, the last pfm process",
		dependencies.Self)
	if dependencies.DryRun {
		finder.plan.Last = "the restart worker a plain pfm restart detaches (pfm internal " + WorkerCommand +
			") — exits after the start phase, the last pfm process"
	}
	return finder.plan
}

// findServices is the services family: every launch agent or user unit pfm
// installs.
func (finder *discoverer) findServices(ctx context.Context) {
	if finder.deps.Services == nil {
		finder.found(FamilyServices, "no service manager on this platform — no supervised services")
		return
	}
	units, detail, err := finder.deps.Services.Units(ctx, FamilyServices, func(name string) bool {
		return strings.HasPrefix(name, pfmLaunchdPrefix) || strings.HasPrefix(name, pfmSystemdPrefix)
	})
	if err != nil {
		finder.failed(FamilyServices, err)
		return
	}
	finder.found(FamilyServices, detail)
	finder.plan.Units = append(finder.plan.Units, units...)
}
