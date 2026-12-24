package chat

import (
	"bytes"
	"context"
	"io"
	"maps"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	fleetscan "github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/place"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// The startup hook outside a Herdr server has nothing to place: it exits 0
// and says nothing.
func TestHerdrPlacesEntryOutsideHerdrIsSilent(t *testing.T) {
	var stderr bytes.Buffer
	if code := HerdrPlacesEntry(&stderr, &paths.MapEnv{}, config.Runtime{}); code != 0 || stderr.Len() != 0 {
		t.Fatalf("outside Herdr: code %d, stderr %q", code, stderr.String())
	}
}

// The scan Herdr placement files chats by carries the recorded space of every
// chat the index holds, the chats the default view lists no row for included;
// a record of a chat that no longer exists reserves nothing.
func TestHerdrPlacesCarriesEveryRecordedSpace(t *testing.T) {
	root := testjail.Fleet(t)
	ctx := context.Background()
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	const id = "a1111111-1111-4111-8111-111111111111"
	seedClaudeChat(t, root, id)
	state := fleetdb.OpenSharedState(ctx, values)
	for chat, space := range map[string]string{id: "glass", "b2222222-2222-4222-8222-222222222222": "epic"} {
		if err := state.SetSpace(ctx, chat, space, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	fleet, err := HerdrPlaces(ctx, &config.Runtime{Paths: values})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{id: "glass"}; !maps.Equal(fleet.Spaces, want) {
		t.Fatalf("spaces = %v, want %v", fleet.Spaces, want)
	}

	// An Enter in a Herdr pane reads the same places ahead, from its own look
	// at the fleet the call above indexed; outside one it reads none.
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	look, err := fleetscan.StartLook(ctx, database, &config.Runtime{Paths: values}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer look.Wait()
	t.Setenv("HERDR_PANE_ID", "")
	outside, wait := WithLook(ctx, look, &config.Runtime{Paths: values})
	wait()
	if outside.Value(placesKey{}) != nil {
		t.Fatal("outside a Herdr pane the places are read ahead")
	}
	t.Setenv("HERDR_PANE_ID", "w1:p1")
	inside, wait := WithLook(ctx, look, &config.Runtime{Paths: values})
	defer wait()
	read, _ := inside.Value(placesKey{}).(func(context.Context) (*place.Fleet, error))
	ahead, err := read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := func(fleet *place.Fleet) place.Fleet {
		aged := *fleet
		for index := range aged.Rows {
			aged.Rows[index].AgeNS = 0
		}
		return aged
	}
	if got, want := now(ahead), now(fleet); len(want.Rows) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("places read ahead = %+v, want %+v", got, want)
	}
}
