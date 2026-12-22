package link

import (
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
)

func TestSortedWalksLinksByName(t *testing.T) {
	cfg := config.LinkConfig{Links: map[string]config.Link{"zeta": {Host: "z"}, "alpha": {Host: "a"}}}
	want := []Named{{Name: "alpha", Link: config.Link{Host: "a"}}, {Name: "zeta", Link: config.Link{Host: "z"}}}
	if got := Sorted(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("Sorted = %#v, want %#v", got, want)
	}
}
