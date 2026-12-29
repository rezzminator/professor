package chatmemory

import (
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestStateSaysWhatItCannotReadAndLiesBesideTheStore(t *testing.T) {
	if got := statePath(paths.Values{StateDB: "/s/pfm/pfm.db"}); got != "/s/pfm/chat-memory.json" {
		t.Fatalf("statePath = %q", got)
	}
	host := newHost(t, 1)
	host.keeper.State = host.path("chat-memory.json")
	host.write("chat-memory.json", "torn")
	host.keeper.start()
	want := "read the kills left untold in " + host.keeper.State + ": "
	if err := host.keeper.load(); err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("load = %v, want %q", err, want)
	}
}
