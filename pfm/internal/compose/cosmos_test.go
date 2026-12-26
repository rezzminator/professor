package compose

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

// seat is a live Claude row on a tmux pane.
func seat(id, name, socket, paneID string) Row {
	return Row{Kind: LiveClaude, ID: id, Name: name, Socket: socket, PaneID: paneID}
}

// call is one message a sender (by uuid) addressed to a target.
func call(at int64, sender, target, message string) fleetdb.CommsEvent {
	return fleetdb.CommsEvent{AtNS: at, Kind: fleetdb.KindCall, SenderUUID: sender, Target: target, Message: message}
}

func nodeWithKey(graph CosmosGraph, key string) (CosmosNode, bool) {
	for _, node := range graph.Nodes {
		if node.Key == key {
			return node, true
		}
	}
	return CosmosNode{}, false
}

func mustNode(t *testing.T, graph CosmosGraph, key string) CosmosNode {
	t.Helper()
	node, found := nodeWithKey(graph, key)
	if !found {
		t.Fatalf("node %q missing: %#v", key, graph.Nodes)
	}
	return node
}

func nodeKeys(graph CosmosGraph) []string {
	var keys []string
	for _, node := range graph.Nodes {
		keys = append(keys, node.Key)
	}
	slices.Sort(keys)
	return keys
}

func trafficByHome(graph CosmosGraph) map[string]int {
	traffic := map[string]int{}
	for home, star := range graph.Stars {
		if star.Home != home {
			traffic["mislabelled "+home] = -1
		}
		traffic[home] = star.TrafficHour
	}
	return traffic
}

// A traffic-free LIVE row is a node, seeded with its own ActivityNS; that seed is a floor, so newer traffic
// wins and Quiet keeps 45 rather than the clock's 100.
func TestBuildCosmosResolvesParticipantsAndAggregatesEdges(t *testing.T) {
	rows := []Row{
		{Kind: LiveClaude, ID: "alpha-id", Name: "Alpha", Socket: "cc-alpha", PaneID: "%1", ActivityNS: 5},
		{Kind: LiveCodex, ID: "beta-id", Name: "Beta", Socket: "cx-beta", PaneID: "%2", ActivityNS: 15},
		{Kind: LiveClaude, ID: "child-id", Name: "Child", Socket: "cc-child", PaneID: "%3", ActivityNS: 30},
		{Kind: LiveClaude, ID: "quiet-id", Name: "Quiet", Socket: "cc-quiet", PaneID: "%4", ActivityNS: 45},
	}
	toBeta := fleetdb.CommsEvent{
		Kind: fleetdb.KindCall, Target: "Beta", ReceiverSocket: "cx-beta", ReceiverPane: "%2",
	}
	first, second := toBeta, toBeta
	first.AtNS, first.SenderUUID, first.SenderLabel, first.Message = 10, "alpha-id", "stale alpha", "first"
	second.AtNS, second.SenderSession, second.Message = 20, "alpha-id", "second"
	graph := BuildCosmos(rows, []fleetdb.CommsEvent{first, second, {
		AtNS: 40, Kind: fleetdb.KindSpawn, SenderSession: "beta-id", Target: "Child", ReceiverSocket: "cc-child",
		Message: "initial prompt",
	}}, 100, true)
	want(t, "state", []any{graph.Err, len(graph.Warnings)}, []any{"", 0})
	node := func(id, name, engine string, last int64) CosmosNode {
		return CosmosNode{
			Key: "chat:id:" + id, Label: resolve.Named(name), Engine: engine, RowKey: id, Live: true, LastNS: last,
		}
	}
	want(t, "nodes", graph.Nodes, []CosmosNode{
		node("alpha-id", "Alpha", "cc", 20),
		node("beta-id", "Beta", "cx", 40),
		node("child-id", "Child", "cc", 40),
		node("quiet-id", "Quiet", "cc", 45),
	})
	want(t, "edges", graph.Edges, []CosmosEdge{
		{
			From: "chat:id:beta-id", To: "chat:id:child-id", Kind: fleetdb.KindSpawn, Count: 1, LastNS: 40,
			LastMessage: "initial prompt",
		},
		{
			From: "chat:id:alpha-id", To: "chat:id:beta-id", Kind: fleetdb.KindCall, Count: 2, LastNS: 20,
			LastMessage: "second",
		},
	})
}

// Which rows seed a node, and at what time.
func TestBuildCosmosSeedsLiveRows(t *testing.T) {
	dual := func(activity int64) []Row {
		row := seat("dual-id", "Dual", "cc-dual", "%1")
		row.ActivityNS = activity
		return []Row{row}
	}
	bg := seat("bg-id", "BGLive", "cc-bg", "%2")
	bg.BG = true
	killed := seat("killed-id", "KilledLive", "cc-killed", "%1")
	killed.Killed = true
	quiet := seat("quiet-id", "Quiet", "cc-quiet", "%1")
	for _, test := range []struct {
		name   string
		rows   []Row
		events []fleetdb.CommsEvent
		now    int64
		live   bool
		last   map[string]int64
	}{
		{
			name: "resumable, killed and BG rows seed nothing", now: 100, live: true,
			rows: []Row{{Kind: ResumeClaude, ID: "resumable-id", Name: "Resumable", ActivityNS: 5}, killed, bg},
			last: map[string]int64{},
		},
		{
			name: "replay seeds nothing, even live rows", now: 100,
			rows: []Row{quiet, {Kind: LiveSplit, Name: "split", Socket: "cc-split", SplitCount: 2, ActivityNS: 5}},
			last: map[string]int64{},
		},
		{
			name: "newer event beats the seed, on one node", now: 100, live: true, rows: dual(10),
			events: []fleetdb.CommsEvent{call(50, "dual-id", "Someone", "hi")},
			last:   map[string]int64{"chat:id:dual-id": 50, "chat:name:Someone": 50},
		},
		{
			name: "older event never moves the seed back", now: 100, live: true, rows: dual(80),
			events: []fleetdb.CommsEvent{call(30, "dual-id", "Someone", "hi")},
			last:   map[string]int64{"chat:id:dual-id": 80, "chat:name:Someone": 30},
		},
		{
			name: "no activity clock seeds at now", now: 555, live: true,
			rows: []Row{seat("zero-id", "Zero", "cc-zero", "%1")},
			last: map[string]int64{"chat:id:zero-id": 555},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			graph := BuildCosmos(test.rows, test.events, test.now, test.live)
			last := map[string]int64{}
			for _, node := range graph.Nodes {
				last[node.Key] = node.LastNS
			}
			want(t, "LastNS by node", last, test.last)
			want(t, "node count", len(graph.Nodes), len(test.last))
		})
	}
}

func TestBuildCosmosEventShapes(t *testing.T) {
	edge := func(from, to, kind, message string, count int, last int64) CosmosEdge {
		return CosmosEdge{From: from, To: to, Kind: kind, Count: count, LastNS: last, LastMessage: message}
	}
	for _, test := range []struct {
		name     string
		events   []fleetdb.CommsEvent
		keys     []string
		edges    []CosmosEdge
		warnings []string
		nodes    []CosmosNode
	}{
		{
			name: "parentless spawn creates only the child",
			events: []fleetdb.CommsEvent{{
				AtNS: 60, Kind: fleetdb.KindSpawn, Target: "Orphan", ReceiverSocket: "cx-orphan", Message: "born",
			}},
			keys:     []string{"chat:session:cx-orphan"},
			warnings: []string{"1 events carry no sender identity — their lines cannot be drawn"},
			nodes:    []CosmosNode{{Key: "chat:session:cx-orphan", Label: resolve.Named("Orphan"), LastNS: 60}},
		},
		{
			name: "a timestamp tie keeps the newest id's message",
			events: []fleetdb.CommsEvent{
				{ID: 2, AtNS: 70, Kind: fleetdb.KindCall, SenderLabel: "Alpha", Target: "Beta", Message: "newest id"},
				{ID: 1, AtNS: 70, Kind: fleetdb.KindCall, SenderLabel: "Alpha", Target: "Beta", Message: "older id"},
			},
			keys:  []string{"chat:name:Alpha", "chat:name:Beta"},
			edges: []CosmosEdge{edge("chat:name:Alpha", "chat:name:Beta", fleetdb.KindCall, "newest id", 2, 70)},
		},
		{
			name:     "an unknown kind is drawn and warned about",
			events:   []fleetdb.CommsEvent{{ID: 9, Kind: "reload", SenderLabel: "A", Target: "B"}},
			keys:     []string{"chat:name:A", "chat:name:B"},
			edges:    []CosmosEdge{edge("chat:name:A", "chat:name:B", "reload", "", 1, 0)},
			warnings: []string{`comms event 9 has unknown kind "reload"; drawn as a message line`},
		},
		{
			// Rows recorded by the retired chat-group feature stay forever: skipped without a warning.
			name:   "the retired group kind is skipped silently",
			events: []fleetdb.CommsEvent{{ID: 9, AtNS: 80, Kind: "group"}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			graph := BuildCosmos(nil, test.events, 100, false)
			want(t, "err", graph.Err, "")
			want(t, "node keys", nodeKeys(graph), test.keys)
			if test.nodes != nil {
				want(t, "nodes", graph.Nodes, test.nodes)
			}
			want(t, "edge count", len(graph.Edges), len(test.edges))
			if len(test.edges) != 0 {
				want(t, "edges", graph.Edges, test.edges)
			}
			want(t, "warning count", len(graph.Warnings), len(test.warnings))
			if len(test.warnings) != 0 {
				want(t, "warnings", graph.Warnings, test.warnings)
			}
		})
	}
}

// A spawn once recorded the receiver's session as a bare name while its own later sends named that session:
// two ghosts for one dead chat.
func TestBuildCosmosDeadChatConvergesSpawnAndCallOnOneGhostNode(t *testing.T) {
	const dead = "cc-1787827285-1466858-781"
	graph := BuildCosmos(nil, []fleetdb.CommsEvent{
		{
			AtNS: 10, Kind: fleetdb.KindSpawn, SenderSession: "parent-session", Target: "ghost",
			ReceiverSocket: dead, Message: "spawned",
		},
		{
			AtNS: 20, Kind: fleetdb.KindCall, SenderSession: dead, Target: "someone-else",
			ReceiverSocket: "/tmp/tmux-1000/other-session", ReceiverPane: "%0", Message: "the dead chat's last reply",
		},
	}, 100, false)
	var matches []string
	for _, key := range nodeKeys(graph) {
		if strings.Contains(key, dead) {
			matches = append(matches, key)
		}
	}
	if len(matches) != 1 {
		t.Fatalf("dead chat %q produced nodes %q, want exactly 1 of %#v", dead, matches, graph.Nodes)
	}
}

func TestBuildCosmosLiveChatStillYieldsOneNodeAcrossSpawnAndCall(t *testing.T) {
	const socket = "/tmp/tmux-1000/cc-1787827285-1466858-781"
	graph := BuildCosmos([]Row{seat("ghost-id", "ghost", socket, "%0")}, []fleetdb.CommsEvent{
		{
			AtNS: 10, Kind: fleetdb.KindSpawn, SenderSession: "parent-session", Target: "ghost",
			ReceiverSocket: socket, ReceiverPane: "%0", Message: "spawned",
		},
		{
			AtNS: 20, Kind: fleetdb.KindCall, SenderUUID: "ghost-id", Target: "someone-else",
			ReceiverSocket: "/tmp/tmux-1000/other-session", ReceiverPane: "%0", Message: "reply",
		},
	}, 100, false)
	count := 0
	for _, node := range graph.Nodes {
		if node.Live && node.Label.String() == "ghost" {
			count++
		}
	}
	want(t, "live nodes labelled ghost", count, 1)
}

// Every identity shape an event has been recorded with resolves to the chat's existing row, under its
// CURRENT label, and mints no second node.
func TestBuildCosmosResolvesRecordedIdentities(t *testing.T) {
	const session = "cc-1787705979-3980493-30867"
	const other = "cc-1787705979-3980493-1"
	receiver := seat("p-do-id", "P:DO", session, "%0")
	sender := seat("sender-id", "Sender", other, "%0")
	// A split window's row carries a socket, no pane id and no transcript id.
	split := Row{Kind: LiveSplit, Name: "alpha+beta", Socket: session, SplitCount: 2}
	spawned := func(socket string) fleetdb.CommsEvent {
		return fleetdb.CommsEvent{
			AtNS: 10, Kind: fleetdb.KindSpawn, SenderLabel: "Parent", Target: "child-at-birth",
			ReceiverSocket: socket, Message: "born",
		}
	}
	splitKey := "chat:pane:" + session + "\t"
	for _, test := range []struct {
		name   string
		rows   []Row
		event  fleetdb.CommsEvent
		keys   []string
		key    string
		label  string
		rowKey string
	}{
		{
			// The receiver's socket is a full path where the row's is bare, and the target is the raw id.
			name: "receiver addressed by a raw session id",
			rows: []Row{receiver, sender},
			event: fleetdb.CommsEvent{
				AtNS: 10, Kind: fleetdb.KindCall, SenderUUID: "sender-id", SenderSession: other,
				SenderLabel: "Sender", Target: session, ReceiverSocket: "/tmp/tmux-1000/" + session,
				ReceiverPane: "%0", Message: "hello",
			},
			keys: []string{"chat:id:p-do-id", "chat:id:sender-id"},
			key:  "chat:id:p-do-id", label: "P:DO", rowKey: "p-do-id",
		},
		{
			name: "sender known only by its tmux session name",
			rows: []Row{receiver},
			event: fleetdb.CommsEvent{
				AtNS: 10, Kind: fleetdb.KindCall, SenderSession: session, Target: "Somebody", Message: "hi",
			},
			keys: []string{"chat:id:p-do-id", "chat:name:Somebody"},
			key:  "chat:id:p-do-id", label: "P:DO", rowKey: "p-do-id",
		},
		{
			name: "spawn receiver recorded with no pane, renamed since",
			rows: []Row{seat("parent-id", "Parent", other, "%0"), seat("child-id", "P:DO", session, "%0")},
			event: fleetdb.CommsEvent{
				AtNS: 10, Kind: fleetdb.KindSpawn, SenderSession: other, Target: "born-as-this",
				ReceiverSocket: "/tmp/tmux-1000/" + session, Message: "born",
			},
			keys: []string{"chat:id:child-id", "chat:id:parent-id"},
			key:  "chat:id:child-id", label: "P:DO", rowKey: "child-id",
		},
		{
			name: "split row, full socket path", rows: []Row{split}, event: spawned("/tmp/tmux-1000/" + session),
			keys: []string{"chat:name:Parent", splitKey}, key: splitKey, label: "alpha+beta", rowKey: RowKey(split),
		},
		{
			// Its own ID is empty, so only compose.RowKey keeps it from reading as a ghost.
			name: "split row, bare session name", rows: []Row{split}, event: spawned(session),
			keys: []string{"chat:name:Parent", splitKey}, key: splitKey, label: "alpha+beta", rowKey: RowKey(split),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			graph := BuildCosmos(test.rows, []fleetdb.CommsEvent{test.event}, 100, false)
			slices.Sort(test.keys)
			want(t, "node keys", nodeKeys(graph), test.keys)
			node := mustNode(t, graph, test.key)
			want(t, "label", node.Label.String(), test.label)
			want(t, "row key", node.RowKey, test.rowKey)
			want(t, "live", node.Live, true)
			want(t, "engine", node.Engine, "cc")
		})
	}
}

// An identity that matched no row must read as unresolved, never as a chat actually called that, and carry no
// RowKey; a resolved one carries its row's.
func TestBuildCosmosUnresolvedIdentityNeverRendersAsAName(t *testing.T) {
	const sender, target = "cc-1787705979-3980493-30867", "cc-1787705979-3980493-999"
	graph := BuildCosmos(nil, []fleetdb.CommsEvent{{
		AtNS: 10, Kind: fleetdb.KindCall, SenderSession: sender, Target: target, Message: "neither end has a row",
	}}, 100, false)
	want(t, "node count", len(graph.Nodes), 2)
	for _, node := range graph.Nodes {
		label := node.Label.String()
		if label == sender || label == target || !strings.Contains(label, "unresolved") {
			t.Fatalf("unresolved node label = %q", label)
		}
		want(t, "ghost row key", node.RowKey, "")
	}
}

func TestRowKeyIsTheOneJoinKeyIDThenSocketPaneThenCWDProject(t *testing.T) {
	for _, test := range []struct {
		name string
		row  Row
		want string
	}{
		{"an ID always wins", Row{Kind: LiveClaude, ID: "row-1", Socket: "cc-x", PaneID: "%1", CWD: "/work/x"}, "row-1"},
		{"no ID: socket and pane", Row{Kind: LiveSplit, Socket: "cc-split"}, LiveSplit.String() + "\x00cc-split\x00"},
		{
			"neither: where it lives",
			Row{Kind: ResumeClaude, CWD: "/work/beta", Project: "beta"},
			ResumeClaude.String() + "\x00/work/beta\x00beta",
		},
	} {
		t.Run(test.name, func(t *testing.T) { want(t, "RowKey", RowKey(test.row), test.want) })
	}
}

// Traffic warms each distinct Home of an event once, inside the window before the clock BuildCosmos was
// handed (replay's past playhead); every home among the nodes has a star.
func TestBuildCosmosStarsCountTrafficOncePerHomeInsideTheHour(t *testing.T) {
	var rows []Row
	for _, at := range []struct{ id, home string }{
		{"a1", "alpha"}, {"a2", "alpha"}, {"b1", "beta"}, {"g1", "gamma"}, {"g2", "gamma"},
	} {
		row := seat(at.id, strings.ToUpper(at.id), "cc-"+at.id, "")
		row.Project = at.home
		rows = append(rows, row)
	}
	const now = int64(240 * time.Hour)
	sent := func(ago time.Duration, from, to string) fleetdb.CommsEvent {
		event := call(now-int64(ago), from, strings.ToUpper(to), "m")
		event.ReceiverSocket = "cc-" + to
		return event
	}
	intra, cross, stale := sent(time.Minute, "a1", "a2"), sent(2*time.Minute, "a1", "b1"),
		sent(2*CosmosTrafficWindow, "g1", "g2")
	for _, test := range []struct {
		name    string
		events  []fleetdb.CommsEvent
		now     int64
		traffic map[string]int
	}{
		{"intra-home warms once", []fleetdb.CommsEvent{intra}, now, map[string]int{"alpha": 1}},
		{
			"cross-home warms both ends; old traffic is cold",
			[]fleetdb.CommsEvent{intra, cross, stale},
			now,
			map[string]int{"alpha": 2, "beta": 1, "gamma": 0},
		},
		{
			"30m before the clock is hot",
			[]fleetdb.CommsEvent{intra},
			intra.AtNS + int64(30*time.Minute),
			map[string]int{"alpha": 1},
		},
		{
			"2h before the clock is cold",
			[]fleetdb.CommsEvent{intra},
			intra.AtNS + int64(2*time.Hour),
			map[string]int{"alpha": 0},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			graph := BuildCosmos(rows, test.events, test.now, false)
			want(t, "traffic by home", trafficByHome(graph), test.traffic)
		})
	}
	all := BuildCosmos(rows, []fleetdb.CommsEvent{intra, cross, stale}, now, false)
	want(t, "homes", len(all.Stars), 3)
	want(t, "gamma LastNS", all.Stars["gamma"].LastNS, stale.AtNS)

	// A seeded-only home earns a star that no seeding warms.
	solo := Row{
		Kind: LiveClaude, ID: "solo-id", Name: "Solo", Socket: "cc-solo", PaneID: "%1", Project: "solohome",
		ActivityNS: 10,
	}
	want(t, "seeded star", trafficByHome(BuildCosmos([]Row{solo}, nil, 100, true)), map[string]int{"solohome": 0})

	// A spawn with no sender identity warns and warms the child's home alone.
	child := Row{Kind: LiveClaude, ID: "child-id", Name: "Child", Socket: "cc-child", Project: "childhome"}
	unsigned := BuildCosmos([]Row{child}, []fleetdb.CommsEvent{{
		AtNS: 10, Kind: fleetdb.KindSpawn, Target: "Child", ReceiverSocket: "cc-child",
	}}, 100, false)
	if len(unsigned.Warnings) != 1 || !strings.Contains(unsigned.Warnings[0], "no sender identity") {
		t.Fatalf("unsigned spawn warnings = %#v", unsigned.Warnings)
	}
	want(t, "unsigned spawn traffic", trafficByHome(unsigned), map[string]int{"childhome": 1})
}

// Replay never prunes a dead node by age; the live sky shows no dead chat at all.
func TestBuildCosmosDoesNotPruneDeadNodesByTime(t *testing.T) {
	events := []fleetdb.CommsEvent{{
		AtNS: 0, Kind: fleetdb.KindCall, SenderLabel: "Ghost", Target: "Someone", Message: "long gone",
	}}
	replay := BuildCosmos(nil, events, int64(10*time.Hour), false)
	want(t, "replay nodes and edges", [2]int{len(replay.Nodes), len(replay.Edges)}, [2]int{2, 1})
	for _, node := range replay.Nodes {
		if !node.Dead || node.DiedNS != 0 {
			t.Fatalf("node %#v: want Dead with DiedNS 0, its only touch", node)
		}
	}
	live := BuildCosmos(nil, events, int64(10*time.Hour), true)
	want(t, "live nodes and edges", [2]int{len(live.Nodes), len(live.Edges)}, [2]int{})
}

// A node with no row is pending within the grace window in both modes (a newborn must not blink out); past
// it, live drops the node and replay keeps it Dead.
func TestBuildCosmosNoRowMatchIsPendingWithinGraceThenDead(t *testing.T) {
	events := []fleetdb.CommsEvent{{
		AtNS: 0, Kind: fleetdb.KindCall, SenderLabel: "Newborn", Target: "Someone", Message: "hi",
	}}
	for _, live := range []bool{false, true} {
		pending := mustNode(t, BuildCosmos(nil, events, int64(CosmosRowGrace), live), "chat:name:Newborn")
		want(t, "dead at the grace boundary", pending.Dead, false)
		gone, found := nodeWithKey(BuildCosmos(nil, events, int64(CosmosRowGrace)+1, live), "chat:name:Newborn")
		if found == live || (found && !gone.Dead) {
			t.Fatalf("live=%t past the grace window: found=%t node=%#v", live, found, gone)
		}
	}
}

// A matched row's Killed is positive evidence: live drops the node and its edges at once, replay keeps the
// ghost.
func TestBuildCosmosKilledRowIsDroppedLiveButKeptInReplay(t *testing.T) {
	row := seat("killed-id", "Killed", "cc-killed", "%1")
	row.Killed = true
	events := []fleetdb.CommsEvent{call(10, "killed-id", "Someone", "last words")}
	live := BuildCosmos([]Row{row}, events, 100, true)
	want(t, "live node keys", nodeKeys(live), []string{"chat:name:Someone"})
	want(t, "live edge count", len(live.Edges), 0)
	replay := BuildCosmos([]Row{row}, events, 100, false)
	want(t, "replay node is dead", mustNode(t, replay, "chat:id:killed-id").Dead, true)
}

// The drop is a final membership pass: the survivor keeps the touch the dropped end's event gave it, and a
// home whose only node went has no star.
func TestBuildCosmosLiveEdgeFilterDropsOnlyTheDeadEndAndItsStar(t *testing.T) {
	alive := seat("alive-id", "Alive", "cc-alive", "%1")
	alive.Project, alive.ActivityNS = "home", 5
	dead := seat("dead-id", "Dead", "cc-dead", "%2")
	dead.Project, dead.Killed = "lonely", true
	event := call(40, "dead-id", "Alive", "last words")
	event.ReceiverSocket = "cc-alive"
	live := BuildCosmos([]Row{alive, dead}, []fleetdb.CommsEvent{event}, 100, true)
	want(t, "live edge count", len(live.Edges), 0)
	want(t, "survivor LastNS", mustNode(t, live, "chat:id:alive-id").LastNS, int64(40))
	_, lonely := live.Stars["lonely"]
	_, home := live.Stars["home"]
	want(t, "stars lonely/home", [2]bool{lonely, home}, [2]bool{false, true})
}

// An event-matched row that is resumable or a BG job is not a live star either; replay keeps them all.
func TestBuildCosmosLiveDropsEventMatchedRowsThatAreNotLive(t *testing.T) {
	alive := seat("live-id", "Live", "cc-live", "%1")
	bg := seat("bg-id", "BGLive", "cc-bg", "%2")
	bg.BG = true
	rows := []Row{
		alive,
		{Kind: ResumeClaude, ID: "resumable-id", Name: "Resumable", ActivityNS: 5},
		{Kind: ResumeCodex, ID: "resumable-codex-id", Name: "ResumableCodex", ActivityNS: 5},
		bg,
	}
	events := []fleetdb.CommsEvent{
		call(10, "resumable-id", "resumable-codex-id", "a"),
		call(11, "live-id", "resumable-id", "b"),
		{AtNS: 12, Kind: fleetdb.KindSpawn, SenderUUID: "live-id", Target: "bg-id", Message: "c"},
	}
	live := BuildCosmos(rows, events, 100, true)
	want(t, "live node keys", nodeKeys(live), []string{"chat:id:live-id"})
	want(t, "live edge count", len(live.Edges), 0)
	replay := BuildCosmos(rows, events, 100, false)
	want(t, "replay node keys", nodeKeys(replay),
		[]string{"chat:id:bg-id", "chat:id:live-id", "chat:id:resumable-codex-id", "chat:id:resumable-id"})
	want(t, "replay edge count", len(replay.Edges), 3)
}
