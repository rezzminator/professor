package transcript

import (
	"strings"
	"testing"
)

func TestOMPActiveFollowsOMPsOwnLeaf(t *testing.T) {
	node := func(id, parent, leaf string) OMPNode {
		return OMPNode{ID: id, Parent: parent, Leaf: leaf, Message: true}
	}
	for _, row := range []struct {
		name   string
		nodes  []OMPNode
		active string
		others int
	}{
		{"empty", nil, "", 0},
		{"line", []OMPNode{node("a", "", "a"), node("b", "a", "b")}, "a b", 0},
		{"two branches", []OMPNode{node("a", "", "a"), node("b", "a", "b"), node("c", "a", "c")}, "a c", 1},
		{"leaf reset", []OMPNode{node("a", "", "a"), node("b", "a", "")}, "", 1},
		{"leaf the file lacks", []OMPNode{node("a", "", "a"), node("b", "a", "b"), node("c", "a", "gone")}, "a b", 1},
		{"cycle", []OMPNode{node("a", "b", "a"), node("b", "a", "b")}, "a b", 0},
	} {
		branch := OMPActive(row.nodes)
		var active []string
		for at := range row.nodes {
			if branch.Active[at] {
				active = append(active, row.nodes[at].ID)
			}
		}
		if got := strings.Join(active, " "); got != row.active || branch.Others != row.others {
			t.Errorf("%s: active %q, others %d; want %q, %d", row.name, got, branch.Others, row.active, row.others)
		}
	}
	record, _ := DecodeOMPRecord([]byte(`{"type":"model_usage","id":"s","parentId":"a","activeLeafId":null}`))
	if at, ok := record.Node(); !ok || at.Leaf != "" || !record.Side() {
		t.Errorf("a null activeLeafId reads as %+v, side %v; want no leaf, a side record", at, record.Side())
	}
}
