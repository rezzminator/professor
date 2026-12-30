package chat

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

// ResumeRestoredOMP is ResumeRestoredSeat for omp, whose restore line (`omp --resume={session file}`) no launcher
// of pfm's stands behind: a chat with a native seat goes back to it through OpenRestoredID, on its own launch.
// handled is false for a chat pfm holds no seat of, which omp resumes as Herdr typed it. A seat that cannot be
// read or whose omp still runs is refused, since the typed line would open the chat a second time, or with none of
// the restrictions it was started with.
func ResumeRestoredOMP(
	ctx context.Context, id string, start RestoredStart, stdout, stderr io.Writer, runtime config.Runtime,
) (handled bool, code int) {
	held, err := restoredOMPSeat(ctx, runtime, id)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal herdr-shell resume-omp: chat %s not resumed: %v\n", id, err)
		return true, 1
	}
	if !held {
		return false, 0
	}
	return true, OpenRestoredID(ctx, id, start, stdout, stderr, &runtime)
}

// restoredOMPSeat says whether a seat whose supervisor is gone holds omp chat id.
func restoredOMPSeat(ctx context.Context, runtime config.Runtime, id string) (bool, error) {
	if err := followRestoredOMP(ctx, runtime, id); err != nil {
		return false, err
	}
	seat, found, err := nativeSeat(ctx, runtime, id, "")
	if err != nil || !found {
		return false, err
	}
	_, alive, err := nativeAlive(ctx, seat, runtime.Paths)
	if err != nil {
		return false, err
	}
	if alive {
		return false, fmt.Errorf("it runs in Herdr pane %s; pfm chat open %s shows it",
			seat.HerdrPane, cmp.Or(seat.Name, id))
	}
	return true, nil
}

// followRestoredOMP gives the seat of the caller's pane chat id when omp had moved to it (/new, /resume, a fork)
// and died before anything recorded that: Herdr itself says the pane ran id, and the seat's supervisor is gone.
func followRestoredOMP(ctx context.Context, runtime config.Runtime, id string) (returnErr error) {
	here := resolve.CallerEnvironment()
	if here.HerdrSocket == "" || here.HerdrPane == "" {
		return nil
	}
	db := fleetdb.OpenSharedState(ctx, runtime.Paths)
	defer func() { returnErr = errors.Join(returnErr, db.Close()) }()
	seat, held, err := db.SeatByPane(ctx, here.HerdrSocket, here.HerdrPane)
	if err != nil || !held || pfmengine.ID(seat.Engine) != pfmengine.OMP || seat.SessionID == id ||
		seat.SeatHostPID <= 0 {
		return err
	}
	named, err := gather.ReadHerdrOMPChat(
		ctx, here.HerdrSocket, here.HerdrPane, runtime.Paths.Roots[pfmengine.OMP],
	)
	if err != nil || named != id {
		return err
	}
	dead, err := gather.HerdrHostDead(gather.NewProcFS(runtime.Paths.ProcRoot), seat)
	if err != nil || !dead {
		return err
	}
	_, err = gather.MoveSeatSession(ctx, db, seat, id)
	return err
}
