package hookentry

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// restricted is the birth's arguments with what restricted the chat in lost, the seat it was lost with: crosschat's
// line for a restored chat is today's and does not hold those flags. A restriction that cannot be carried, or a
// recipe that cannot be read, refuses the start.
func (birth seatBirth) restricted(ctx context.Context, lost string) ([]string, error) {
	if birth.recipe.Engine != pfmengine.OMP {
		return birth.run.Args, nil
	}
	state := fleetdb.OpenSharedState(ctx, birth.runtime.Paths)
	saved, err := state.ReadSeatRun(lost)
	if errors.Is(err, fs.ErrNotExist) { // a seat that recorded no launch names no restriction
		saved, err = fleetdb.SeatRun{}, nil
	}
	if err = errors.Join(err, state.Close()); err != nil {
		return nil, fmt.Errorf("read what restricted the chat before it was lost: %w", err)
	}
	args, err := action.CarryOMPRestrictions(saved.Args, birth.run.Args)
	if err != nil {
		return nil, fmt.Errorf("the chat would come back with more permission than it had: %w", err)
	}
	return args, nil
}

// ompSession is the session omp's arguments start or resume: a fork's --session-id is its own, and the session
// it forks is another chat's.
func ompSession(args []string) string {
	for _, flag := range []string{action.OMPSessionIDFlag, action.OMPResumeFlag} {
		for index, arg := range args {
			if arg == "--" {
				break
			}
			if value, joined := strings.CutPrefix(arg, flag+"="); joined {
				return value
			}
			if arg == flag && index+1 < len(args) {
				return args[index+1]
			}
		}
	}
	return ""
}
