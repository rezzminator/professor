package paint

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

// The startup hook outside a Herdr server has nothing to place: exit 0, silent.
func TestHerdrPlacesEntryOutsideHerdrIsSilent(t *testing.T) {
	var stderr bytes.Buffer
	if code := PlacesEntry(&stderr, &paths.MapEnv{}, config.Runtime{}); code != 0 || stderr.Len() != 0 {
		t.Fatalf("outside Herdr: code %d, stderr %q", code, stderr.String())
	}
}

// The placement scan carries every indexed chat's space, unlisted ones too; a gone chat reserves none.
func TestHerdrPlacesCarriesEveryRecordedSpace(t *testing.T) {
	root := testjail.Fleet(t)
	ctx := context.Background()
	values := got(paths.Resolve())(t)
	const id = "a1111111-1111-4111-8111-111111111111"
	seedClaudeChat(t, root, id)
	state := fleetdb.OpenSharedState(ctx, values)
	for chat, space := range map[string]string{id: "glass", "b2222222-2222-4222-8222-222222222222": "epic"} {
		must(t, state.SetSpace(ctx, chat, space, 1))
	}
	must(t, state.Close())
	fleet := got(Places(ctx, &config.Runtime{Paths: values}))(t)
	if want := map[string]string{id: "glass"}; !maps.Equal(fleet.Spaces, want) {
		t.Fatalf("spaces = %v, want %v", fleet.Spaces, want)
	}

	// An Enter in a Herdr pane reads the same places ahead; outside one it reads none.
	database := got(store.Open())(t)
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	look := got(fleetscan.StartLook(ctx, database, &config.Runtime{Paths: values}, io.Discard))(t)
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
	ahead := got(read(ctx))(t)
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
