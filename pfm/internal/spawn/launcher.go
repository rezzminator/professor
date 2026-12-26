package spawn

import (
	"context"
	"fmt"
	"sort"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/naming"
)

// launchers are the engines pfm offers a new chat of wherever its own rows do not.
var launchers = map[pfmengine.ID]bool{}

func RegisterLauncher(id pfmengine.ID) {
	if launchers[id] {
		panic(fmt.Sprintf("spawn: launcher for engine %q registered twice", id))
	}
	launchers[id] = true
}

func RegisteredLaunchers() []pfmengine.ID {
	ids := make([]pfmengine.ID, 0, len(launchers))
	for id := range launchers {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(left, right int) bool { return ids[left] < ids[right] })
	return ids
}

func RenameCodex(
	ctx context.Context,
	door pfmcall.Screen,
	target pfmcall.Target,
	name string,
	timings Timings,
	trace Trace,
) (string, error) {
	if err := naming.ValidateLabel(name); err != nil {
		return "", err
	}
	door = startKeyGuard{door}
	named, warning, blocked := nameCodexThread(ctx, door, target, name, timings, trace, codexRenameProof())
	if blocked && warning == "" {
		warning = "composer unavailable; thread was not renamed"
	}
	if !named && warning == "" {
		warning = "thread rename was not confirmed"
	}
	return warning, nil
}
