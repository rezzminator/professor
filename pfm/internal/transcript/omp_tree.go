package transcript

import "github.com/rezzminator/professor/pfm/internal/pyvalue"

// Side reports a record written beside the conversation: it hangs off its
// parent and leaves the active leaf where it was.
func (record *OMPRecord) Side() bool {
	return record.ActiveLeafID != nil && record.leaf() != record.ID
}

// leaf is the active leaf once record is the newest entry: the one it names,
// "" for none, else itself.
func (record *OMPRecord) leaf() string {
	if record.ActiveLeafID == nil {
		return record.ID
	}
	id, _ := pyvalue.String(record.ActiveLeafID)
	return id
}

// OMPNode is one entry's place in the tree.
type OMPNode struct {
	ID, Parent, Leaf string
	// Message marks a message on a line of the conversation, not beside it.
	Message bool
}

// Node is the record's place in the tree; ok is false for a record outside it
// (the title slot, the header, an entry of a file older than entry ids).
func (record *OMPRecord) Node() (node OMPNode, ok bool) {
	if record.ID == "" || record.Type == OMPSession || record.Type == OMPTitle {
		return OMPNode{}, false
	}
	node = OMPNode{ID: record.ID, Leaf: record.leaf(), Message: record.Type == OMPMessageEntry && !record.Side()}
	if record.ParentID != nil {
		node.Parent = *record.ParentID
	}
	return node, true
}

// OMPBranch is what OMPActive finds in a tree.
type OMPBranch struct {
	// Active says of each node whether it is on the active branch.
	Active []bool
	// Others counts the other branches: the ends of the message lines off the active one.
	Others int
	// Missing are the parents the active branch names and the file lacks; the branch goes on from the
	// entry written before the one that names it.
	Missing []string
}

// OMPActive walks nodes, in file order, from the active leaf to the root. The
// leaf is the one omp rebuilds on load: what the last entry leaves active, or,
// when the file lacks that entry, the newest entry that is its own leaf.
func OMPActive(nodes []OMPNode) OMPBranch {
	branch := OMPBranch{Active: make([]bool, len(nodes))}
	if len(nodes) == 0 {
		return branch
	}
	at := make(map[string]int, len(nodes))
	for index := range nodes {
		at[nodes[index].ID] = index
	}
	leaf := nodes[len(nodes)-1].Leaf
	current, known := at[leaf]
	if !known && leaf != "" {
		for index := len(nodes) - 1; index >= 0 && !known; index-- {
			current, known = index, nodes[index].Leaf == nodes[index].ID
		}
	}
	for known && !branch.Active[current] {
		branch.Active[current] = true
		parent := nodes[current].Parent
		if parent == "" {
			break
		}
		next, found := at[parent]
		if !found {
			branch.Missing = append(branch.Missing, parent)
			next, found = current-1, current > 0
		}
		current, known = next, found
	}
	// A child is written after its parent, so one pass from the end meets every line's end first.
	goesOn := map[string]bool{}
	for index := len(nodes) - 1; index >= 0; index-- {
		node := &nodes[index]
		if branch.Active[index] {
			continue
		}
		if node.Message && !goesOn[node.ID] {
			branch.Others++
		}
		if node.Message || goesOn[node.ID] {
			goesOn[node.Parent] = true
		}
	}
	return branch
}
