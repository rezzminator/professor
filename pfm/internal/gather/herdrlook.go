package gather

import (
	"context"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// HerdrLook proves the seats of one listing over a shared state store its
// caller holds open, from one pane.list per Herdr server, asked for when the
// first seat on it is proved. It is for one pass, never kept.
type HerdrLook struct {
	db   *fleetdb.Store
	proc ProcFS

	mu       sync.Mutex
	listings map[string]func() *herdrListing
}

// NewHerdrLook returns a look over db.
func NewHerdrLook(db *fleetdb.Store, values paths.Values) *HerdrLook {
	return &HerdrLook{db: db, proc: NewProcFS(values.ProcRoot), listings: map[string]func() *herdrListing{}}
}

// Resolve is ResolveHerdrSeat from the look's own listing. That listing only
// ever proves a seat: one it does not is proved again as Herdr stands now, so
// a pane born, moved or closed since the look is judged as it is.
func (look *HerdrLook) Resolve(ctx context.Context, seat fleetdb.Seat) (fleetdb.Seat, bool, error) {
	if listing := look.listing(ctx, seat.HerdrSocket); listing != nil {
		if proved, owned, err := proveHerdrSeatSnapshot(
			ctx,
			look.db,
			look.proc,
			seat,
			listing,
			false,
		); err == nil &&
			owned {
			return proved, true, nil
		}
	}
	return ProveHerdrSeat(ctx, look.db, look.proc, seat)
}

// listing is socket's pane.list, nil when it could not be read: the proof then
// asks Herdr itself and names the failure.
func (look *HerdrLook) listing(ctx context.Context, socket string) *herdrListing {
	look.mu.Lock()
	read, asked := look.listings[socket]
	if !asked {
		read = sync.OnceValue(func() *herdrListing {
			_, listing, err := probeHerdrPanes(ctx, socket)
			if err != nil {
				return nil
			}
			return listing
		})
		look.listings[socket] = read
	}
	look.mu.Unlock()
	return read()
}
