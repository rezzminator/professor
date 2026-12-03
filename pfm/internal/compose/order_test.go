package compose

import (
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// TestNewKindForStartsEachEnginesOwnChat: every registered engine has a
// new-chat row kind that starts that engine; an unregistered one has none.
func TestNewKindForStartsEachEnginesOwnChat(t *testing.T) {
	engines := pfmengine.All()
	if len(engines) == 0 {
		t.Fatal("pfmengine.All() registers no engine")
	}
	for _, id := range engines {
		kind, ok := NewKindFor(id)
		if !ok || !IsNewChatKind(kind) || EngineForKind(kind) != id {
			t.Fatalf("NewKindFor(%s) = %s, %t; want a new-chat kind of engine %s", id, kind, ok, id)
		}
	}
	if kind, ok := NewKindFor("nosuch"); ok || kind != 0 {
		t.Fatalf("NewKindFor(nosuch) = %s, %t; want unknown, false", kind, ok)
	}
}
