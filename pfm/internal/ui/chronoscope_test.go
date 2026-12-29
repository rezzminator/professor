package ui

import (
	"math"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

// say is one ledger event, ago before fixtureNowNS, from one fixture row to another.
func say(kind string, ago time.Duration, from, to compose.Row, message string) fleetdb.CommsEvent {
	return fleetdb.CommsEvent{
		AtNS: fixtureNowNS - int64(ago), Kind: kind,
		SenderUUID: from.ID, Target: to.Name, ReceiverSocket: to.Socket, Message: message,
	}
}

// cosmosTab opens the cosmos tab on snapshot with the graph its rows and events build.
func cosmosTab(snapshot Snapshot, live bool, events ...fleetdb.CommsEvent) Model {
	snapshot.Cosmos = compose.BuildCosmos(snapshot.Rows, events, fixtureNowNS, live)
	model := NewModel(snapshot)
	model.tab = TabCosmos
	return model
}

// sampled seeds the replay timeline the way a sample does.
func sampled(model Model, events []fleetdb.CommsEvent) Model {
	model.cosmosEvents = events
	model.rebuildCosmosTimeline()
	return model
}

func ledger(model Model) Model {
	return sampled(model, cosmosGoldenEvents(model.cosmosNowNS, model.rows))
}

func named(name, home string) compose.CosmosNode {
	return compose.CosmosNode{Key: "chat:name:" + name, Label: resolve.Named(name), Home: home}
}

func talk(from, to string) compose.CosmosEdge {
	return compose.CosmosEdge{From: from, To: to, Kind: fleetdb.KindCall, Count: 1, LastNS: fixtureNowNS}
}

func layoutOf(model Model, canvas *Canvas, graph compose.CosmosGraph, now time.Time) cosmosFrame {
	return cosmosLayout(canvas, model.cosmosSeats, cosmosNodeMap(graph.Nodes), graph.Edges, now,
		model.skyEnabled, model.classicSky, model.cosmosFocus)
}

func drawn(model Model, graph compose.CosmosGraph, now time.Time) *Canvas {
	canvas := NewCanvas(114, 22)
	model.drawCosmosUniverse(canvas, graph, now, now)
	return canvas
}

// The scrub builds the past from a prefix of the sampled events and never touches the live graph.
func TestChronoscopeScrubCutsThePastFromTheSameEvents(t *testing.T) {
	sizes := func(what string, graph compose.CosmosGraph, nodes, edges int) {
		t.Helper()
		check(t, len(graph.Nodes) == nodes && len(graph.Edges) == edges,
			"%s = %d nodes, %d edges, want %d and %d", what, len(graph.Nodes), len(graph.Edges), nodes, edges)
	}
	model := ledger(cosmosGoldenModel(120))
	sizes("setup: live graph", model.cosmos, 3, 2)

	past := press(t, model, printableKey('['))
	check(t, past.cosmosPast != nil, "[ did not enter replay")
	sizes("5-minute-back cut", past.viewGraph(), 2, 1)
	sizes("live graph after the scrub", past.cosmos, 3, 2)

	live := press(t, past, printableKey(']'))
	check(t, live.cosmosPast == nil, "] landing on now did not return to live: %#v", live.cosmosPast)
	same(t, "cosmosViewNS back on live", live.cosmosViewNS, live.cosmosNowNS)
	sizes("live graph after return", live.viewGraph(), 3, 2)
}

func TestChronoscopeRefusesByNameBeforeTheFirstSample(t *testing.T) {
	model := cosmosGoldenModel(80)
	check(t, model.cosmosTimeline == nil, "setup: a fresh model already has a timeline")
	pressed := press(t, model, printableKey('['))
	check(t, pressed.cosmosPast == nil, "scrub before the first sample entered replay anyway")
	same(t, "cosmosStatus", pressed.cosmosStatus,
		"the ledger has not been sampled yet — the first sample lands within 2s of focusing")
	same(t, "query row", ansi.Strip(pressed.renderQuery(80)),
		" cosmos  the ledger has not been sampled yet — the first sample lands within 2s…")
}

// No amount of scrubbing passes the 24h CosmosWindow, and the floor names itself.
func TestChronoscopeClampsAtTheWindowFloor(t *testing.T) {
	model := ledger(cosmosGoldenModel(80))
	for range 30 {
		model = press(t, model, printableKey('{'))
	}
	same(t, "cosmosViewNS", model.cosmosViewNS, model.cosmosNowNS-int64(compose.CosmosWindow))
	has(t, model.cosmosStatus, "24h")
}

func TestChronoscopePlayAdvancesAtSixtyTimesAndSnapsToLive(t *testing.T) {
	playing := press(t, ledger(cosmosSkyGoldenModel(80)), printableKey(' '))
	check(t, playing.cosmosPast != nil && playing.cosmosPlaying,
		"space did not start playback: past=%#v playing=%v", playing.cosmosPast, playing.cosmosPlaying)
	before := playing.cosmosViewNS
	same(t, "playhead after space", before, playing.cosmosNowNS-int64(time.Hour))

	now := playing.cosmosNowNS + int64(time.Second)
	updated, cmd := playing.Update(cosmosTickMsg{generation: playing.cosmosTickGeneration, nowNS: now})
	check(t, cmd != nil, "a live cosmos tick returned no follow-up command")
	model := updated.(Model)
	advanced := model.cosmosViewNS - before
	check(t, math.Abs(float64(advanced)-float64(60*time.Second)) <= float64(2*time.Millisecond),
		"one real second advanced the playhead by %s, want ~60s", time.Duration(advanced))

	now = model.cosmosNowNS
	for range 65 { // 60 ledger-seconds per tick crosses "now"
		now += int64(time.Second)
		model = send(model, cosmosTickMsg{generation: model.cosmosTickGeneration, nowNS: now})
	}
	check(t, model.cosmosPast == nil && !model.cosmosPlaying,
		"playback did not snap back to live: past=%#v playing=%v", model.cosmosPast, model.cosmosPlaying)

	refused := press(t, ledger(cosmosGoldenModel(80)), printableKey(' ')) // --no-sky
	check(t, refused.cosmosPast == nil && !refused.cosmosPlaying,
		"--no-sky started playback anyway: past=%#v playing=%v", refused.cosmosPast, refused.cosmosPlaying)
	has(t, refused.cosmosStatus, "--no-sky")
}

// A row killed now is dropped from the live graph, yet replay draws it as a dim static ghost.
func TestChronoscopeReplayRendersADeadChatAsAGhostNotAnAlarm(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	snapshot.NoSky = false // the ghost rule must hold with the sky on
	rows := snapshot.Rows
	rows[0].Killed = true
	rows[0].Name = "Ghosty"
	oldEvent := say(fleetdb.KindCall, 10*time.Minute, rows[0], rows[1], "dying words")
	model := cosmosTab(snapshot, true, oldEvent)
	deadKey := "chat:id:" + rows[0].ID
	_, kept := cosmosNodeByKey(model.cosmos, deadKey)
	check(t, !kept, "the live graph kept the killed row's node: %#v", model.cosmos.Nodes)

	replay := press(t, sampled(model, []fleetdb.CommsEvent{oldEvent}), printableKey('['))
	check(t, replay.cosmosPast != nil, "[ did not enter replay")
	// Seats ease toward their targets; settle them so the frame is not a transient overlap.
	for _, seat := range replay.cosmosSeats {
		seat.Angle, seat.Ring = seat.Target, seat.RingTarget
	}
	deadNode, found := cosmosNodeByKey(replay.viewGraph(), deadKey)
	check(t, found, "the replayed past dropped the node entirely: %#v", replay.viewGraph().Nodes)
	check(t, deadNode.Dead, "replayed node should be Dead: %#v", deadNode)
	has(t, ansi.Strip(replay.View().Content), "Ghosty")

	canvas := NewCanvas(114, 22)
	now := time.Unix(0, replay.cosmosNowNS)
	graph := replay.viewGraph()
	replay.drawCosmosUniverse(canvas, graph, now, time.Unix(0, replay.cosmosViewNS))
	point, ok := layoutOf(replay, canvas, graph, now).points[deadKey]
	check(t, ok, "the layout seated no point for the dead node")
	colX, colY := int(point.x)/2, int(point.y)/4
	check(t, colX >= 0 && colX < canvas.Cols && colY >= 0 && colY < canvas.Rows,
		"the ghost's glyph landed off-canvas at (%d,%d)", colX, colY)
	same(t, "replayed dead glyph color", canvas.cells[colY*canvas.Cols+colX].fg,
		scaleRGB(cosmosNodeColor(deadNode), 0.35))
}

func TestChronoscopeEmptyPastNamesTheMomentNotTheLedger(t *testing.T) {
	t.Run("an empty past names the moment; ledger health rides over the replay", func(t *testing.T) {
		utcClock(t)
		pressed := press(t, sampled(cosmosGoldenModel(80), []fleetdb.CommsEvent{}), printableKey('['))
		empty := ansi.Strip(pressed.renderCosmosPanel(80, 9))
		pressed.cosmos.Err = "sqlite: database is locked"
		golden(t, "ui_cosmos_replay_empty.txt", empty+"\n"+ansi.Strip(pressed.renderCosmosPanel(80, 9)))
	})
	t.Run("a truncation warning survives the cut into the replay graph", func(t *testing.T) {
		model := ledger(cosmosGoldenModel(80))
		model.cosmos.Warnings = append(model.cosmos.Warnings, compose.CosmosTruncationWarning)
		pressed := press(t, model, printableKey('['))
		check(t, pressed.cosmosPast != nil, "[ did not enter replay")
		has(t, strings.Join(pressed.cosmosPast.Warnings, "\n"), compose.CosmosTruncationWarning)
	})
}

// ↑/↓ cycle and wrap; a refresh that drops the selected node clears the reticle, never retargets it.
func TestNavigatorSelectionCyclesAndReconciles(t *testing.T) {
	model := cosmosTestModel(120, true)
	model.tab = TabCosmos
	nodes := model.viewGraph().Nodes
	check(t, len(nodes) == 2, "setup: want exactly 2 nodes, got %#v", nodes)

	down, up := specialKey(tea.KeyDown), specialKey(tea.KeyUp)
	down1 := press(t, model, down)
	same(t, "first ↓", down1.cosmosSelected, nodes[0].Key)
	down2 := press(t, down1, down)
	same(t, "second ↓", down2.cosmosSelected, nodes[1].Key)
	same(t, "third ↓ wraps", press(t, down2, down).cosmosSelected, nodes[0].Key)
	fresh := cosmosTestModel(120, true)
	fresh.tab = TabCosmos
	same(t, "↑ from no selection", press(t, fresh, up).cosmosSelected, nodes[1].Key)
	has(t, down2.cosmosSelectionHUD(), "RR", "codex", "alpha", "in 1", "out 0")

	next := fixtureSnapshot(120)
	next.Cosmos = compose.BuildCosmos(next.Rows, []fleetdb.CommsEvent{
		{
			AtNS:       fixtureNowNS,
			Kind:       fleetdb.KindCall,
			SenderUUID: next.Rows[1].ID,
			Target:     next.Rows[4].Name,
			Message:    "unrelated traffic",
		},
	}, fixtureNowNS, false)
	refreshed := send(down1, RefreshMsg{Snapshot: next})
	same(t, "selection after its node was dropped", refreshed.cosmosSelected, "")
	_, there := cosmosNodeByKey(refreshed.cosmos, nodes[1].Key)
	check(t, there, "setup: the other node should survive: a reconcile, not a wipe")
}

// enter opens the selected live row; a ghost, a vanished chat and no selection are refused by name.
func TestNavigatorEnterOpensTheSelectedRow(t *testing.T) {
	cosmos := func() Model {
		model := cosmosTestModel(120, true)
		model.tab = TabCosmos
		return model
	}
	model := cosmos()
	var rowKey string
	for _, node := range model.viewGraph().Nodes {
		if node.RowKey != "" {
			model.cosmosSelected, rowKey = node.Key, node.RowKey
		}
	}
	check(t, rowKey != "", "setup: no node in the fixture graph carries a RowKey")
	opened, cmd := applyKey(t, model, specialKey(tea.KeyEnter))
	check(t, cmd != nil, "enter on a live node returned no command")
	_, quit := cmd().(tea.QuitMsg)
	check(t, quit, "enter on a live node did not quit: %#v", cmd())
	result := opened.Result()
	check(t, result.Kind == OutcomeSelected && result.Row.ID == rowKey,
		"Result() = %#v, want OutcomeSelected with Row.ID %q", result, rowKey)

	ghost := cosmos()
	ghost.cosmos.Nodes = append(ghost.cosmos.Nodes, named("ghost", ""))
	ghost.cosmosSelected = "chat:name:ghost"
	refused, cmd := applyKey(t, ghost, specialKey(tea.KeyEnter))
	check(t, cmd == nil && refused.outcome != OutcomeSelected, "enter on a ghost opened it: %v", refused.outcome)
	has(t, refused.cosmosStatus, "ghost")

	refused, cmd = applyKey(t, cosmos(), specialKey(tea.KeyEnter))
	check(t, cmd == nil, "enter with nothing selected returned a quit command")
	has(t, refused.cosmosStatus, "nothing selected")

	gone := cosmos()
	vanished := named("Vanished", "")
	vanished.Key, vanished.Dead = "chat:name:vanished", true
	gone.cosmosPast = &compose.CosmosGraph{Nodes: []compose.CosmosNode{vanished}}
	gone.cosmosSelected = vanished.Key
	refused, cmd = applyKey(t, gone, specialKey(tea.KeyEnter))
	check(t, cmd == nil, "enter on a replay ghost with no RowKey returned a quit command")
	same(t, "cosmosStatus", refused.cosmosStatus,
		"enter needs a live chat — Vanished is gone; only the ledger remembers it")
}

// The reticle keeps the selected node's edges at full light, dims the others and halos the node.
func TestNavigatorSpotlightDimsEveryOtherEdge(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	snapshot.NoSky = true // the plain rail, no comet, wind or twinkle
	rows := snapshot.Rows
	model := cosmosTab(snapshot, false,
		say(fleetdb.KindCall, time.Minute, rows[0], rows[1], "touches the selection"),
		say(fleetdb.KindCall, time.Minute, rows[4], rows[5], "does not touch the selection"))
	selectedKey := "chat:id:" + rows[0].ID
	graph := model.cosmos
	now := time.Unix(0, model.cosmosNowNS)
	frame := layoutOf(model, NewCanvas(114, 22), graph, now)

	midpoints := map[bool]int{}
	for _, edge := range graph.Edges {
		rail := cosmosEdgeRail(frame.points[edge.From], frame.points[edge.To], frame.cx, frame.cy)
		x, y := BezierPoint(rail.x0, rail.y0, rail.cpx, rail.cpy, rail.x1, rail.y1, 0.5)
		midpoints[edge.From == selectedKey || edge.To == selectedKey] = (int(y)/4)*114 + int(x)/2
	}
	check(t, len(midpoints) == 2, "setup: want one touching and one unrelated edge: %#v", graph.Edges)

	baseline := drawn(model, graph, now)
	selected := model
	selected.cosmosSelected = selectedKey
	spotlighted := drawn(selected, graph, now)
	same(t, "the selected node's own edge", spotlighted.dotLuma[midpoints[true]], baseline.dotLuma[midpoints[true]])
	before, after := baseline.dotLuma[midpoints[false]], spotlighted.dotLuma[midpoints[false]]
	check(t, after < before, "an edge not touching the selection was not dimmed: before=%v after=%v", before, after)

	point := frame.points[selectedKey]
	haloHits := 0
	for index := range 12 {
		angle := 2 * math.Pi * float64(index) / 12
		px := int(point.x + 2.2*math.Cos(angle)*1.6)
		py := int(point.y + 2.2*math.Sin(angle))
		if px < 0 || py < 0 || px >= spotlighted.PW() || py >= spotlighted.PH() {
			continue
		}
		if spotlighted.dots[(py/4)*spotlighted.Cols+px/2] != 0 {
			haloHits++
		}
	}
	check(t, haloHits >= 6, "halo dots around the selected node = %d/12, want most of the ring", haloHits)
}

// s centres one system, pushes every other system's chats off the frame and counts what is drawn.
func TestSystemFocusCyclesAndPushesOtherStarsOffFrame(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	rows := snapshot.Rows
	model := cosmosTab(snapshot, false,
		say(fleetdb.KindCall, 0, rows[0], rows[1], "inside alpha"),
		say(fleetdb.KindSpawn, 0, rows[0], rows[4], "leaves for beta"))
	s := printableKey('s')
	focused := press(t, model, s)
	same(t, "first s", focused.cosmosFocus, "alpha")

	canvas := NewCanvas(114, 22)
	graph := focused.viewGraph()
	frame := layoutOf(focused, canvas, graph, time.Unix(0, focused.cosmosNowNS))
	same(t, "focused star", frame.starPoints["alpha"], cosmosPoint{x: frame.cx, y: frame.cy})
	for _, node := range graph.Nodes {
		if node.Home != "beta" {
			continue
		}
		check(t, frame.hidden[node.Key], "node %q of the unfocused system was not marked hidden", node.Key)
		p := frame.points[node.Key]
		check(t, p.x < 0 || p.x >= float64(canvas.PW()) || p.y < 0 || p.y >= float64(canvas.PH()),
			"hidden node %q still landed inside the frame: %#v", node.Key, p)
	}
	same(t, "subheader", focused.renderCosmosSubheader(),
		" cosmos · ⌖ alpha · 2 chats · 1 edges · 1 leave the system · last 24h")
	beta := press(t, focused, s)
	same(t, "second s", beta.cosmosFocus, "beta")
	same(t, "s past the last home", press(t, beta, s).cosmosFocus, "")
}

// Past cosmosRingCap the busiest six take the faster inner ring; a ring change eases, never teleports.
func TestKeplerRingsSplitACrowdedSystemByActivity(t *testing.T) {
	model := cosmosTestModel(120, true)
	nodes := make([]compose.CosmosNode, 9)
	for i := range nodes {
		nodes[i] = named("crowd"+string(rune('0'+i)), "crowded")
		nodes[i].LastNS = int64(8 - i) // crowd0 newest
	}
	model.cosmos.Nodes, model.cosmos.Edges = nodes, nil
	model.mergeCosmosSeats()

	innerFactor, outerFactor := cosmosRingFactor(0, 2), cosmosRingFactor(1, 2)
	for i, node := range nodes {
		seat := model.cosmosSeats[node.Key]
		check(t, seat != nil, "no seat for %q", node.Key)
		want := innerFactor
		if i >= 6 {
			want = outerFactor
		}
		same(t, node.Key+" RingTarget", seat.RingTarget, want)
	}
	check(t, cosmosRingSpeed(innerFactor) > cosmosRingSpeed(outerFactor),
		"inner ring speed %v should exceed outer %v", cosmosRingSpeed(innerFactor), cosmosRingSpeed(outerFactor))
	canvas := NewCanvas(114, 22)
	now := time.Unix(0, model.cosmosNowNS)
	rings := cosmosLayout(canvas, model.cosmosSeats, cosmosNodeMap(nodes), nil, now, false, false, "").rings["crowded"]
	check(t, len(rings) == 2 && rings[0] == innerFactor && rings[1] == outerFactor,
		"rings = %v, want [%v %v] ascending", rings, innerFactor, outerFactor)

	inner, outer := model.cosmosSeats[nodes[0].Key], model.cosmosSeats[nodes[8].Key]
	innerBefore, outerBefore := inner.Orbit, outer.Orbit
	model.advanceCosmos(model.cosmosNowNS + int64(time.Second))
	check(t, inner.Orbit-innerBefore > outer.Orbit-outerBefore,
		"inner orbit delta %v did not exceed outer %v", inner.Orbit-innerBefore, outer.Orbit-outerBefore)

	hot := model.cosmosSeats[nodes[0].Key]
	check(t, hot.Ring == hot.RingTarget, "setup: a fresh seat should start settled: %#v", hot)
	nodes[0].LastNS = -100 // now the quietest: demoted
	model.cosmos.Nodes = nodes
	model.mergeCosmosSeats()
	reseated := model.cosmosSeats[nodes[0].Key]
	same(t, "demoted RingTarget", reseated.RingTarget, outerFactor)
	check(t, reseated.Ring != reseated.RingTarget, "a ring change snapped instantly: Ring = %v", reseated.Ring)
	model.advanceCosmos(model.cosmosNowNS + int64(200*time.Millisecond))
	check(t, reseated.Ring != innerFactor && reseated.Ring != outerFactor,
		"after a small tick the seat reached an endpoint (%v), want it between", reseated.Ring)
}

func TestLabelNudgeStepsAroundTextAndNeverLeavesTheCanvas(t *testing.T) {
	t.Run("TextFree table", func(t *testing.T) {
		canvas := NewCanvas(10, 5)
		canvas.Text(2, 2, "AB", RGB{1, 1, 1}, false)
		canvas.Dot(0, 0, RGB{1, 1, 1}) // braille-only cell in row 0
		for _, test := range []struct {
			name    string
			x, y, n int
			want    bool
		}{
			{"a free row is free", 5, 2, 2, true},
			{"an occupied row is not free", 2, 2, 2, false},
			{"a braille-only cell counts as free", 0, 0, 1, true},
			{"a row below the canvas counts as free", 0, 99, 1, true},
			{"a row above the canvas counts as free", 0, -1, 1, true},
		} {
			same(t, test.name, canvas.TextFree(test.x, test.y, test.n), test.want)
		}
	})

	// stacked puts the named nodes on the exact same point of a classic sky and draws it.
	stacked := func(_ *testing.T, angle float64, rows int, names ...string) (Model, *Canvas, string) {
		model := cosmosTestModel(60, true)
		model.classicSky = true
		model.cosmos = compose.CosmosGraph{}
		for _, name := range names {
			model.cosmos.Nodes = append(model.cosmos.Nodes, named(name, ""))
		}
		model.mergeCosmosSeats()
		for _, seat := range model.cosmosSeats {
			seat.Angle, seat.Target = angle, angle
		}
		canvas := NewCanvas(60, rows)
		now := time.Unix(0, model.cosmosNowNS)
		model.drawCosmosUniverse(canvas, model.cosmos, now, now)
		return model, canvas, ansi.Strip(canvas.render())
	}
	t.Run("colliding labels land on different rows", func(t *testing.T) {
		_, _, text := stacked(t, 0, 20, "AAAAAAAAAAAAAA", "BBBBBBBBBBBBBB")
		lineOf := func(needle string) int {
			for index, line := range strings.Split(text, "\n") {
				if strings.Contains(line, needle) {
					return index
				}
			}
			return -1
		}
		rowA, rowB := lineOf("AAAA"), lineOf("BBBB")
		check(t, rowA >= 0 && rowB >= 0 && rowA != rowB,
			"labels on rows %d and %d, want two different rows\n%s", rowA, rowB, text)
	})
	t.Run("a label pinned at row 0 accepts the overlap instead of vanishing", func(t *testing.T) {
		// Angle -π/2 is the top of the ellipse; 7 rows puts that seat on row 0.
		model, canvas, text := stacked(t, -math.Pi/2, 7, "AAAA", "BBBB", "CCCC")
		now := time.Unix(0, model.cosmosNowNS)
		frame := cosmosLayout(canvas, model.cosmosSeats, cosmosNodeMap(model.cosmos.Nodes), nil, now, false, true, "")
		same(t, "setup: seated row", int(frame.points["chat:name:AAAA"].y)/4, 0)
		has(t, text, "CCCC")
	})
}

func TestCosmosLegendNamesOnlyWhatTheSkyDraws(t *testing.T) {
	golden(t, "ui_cosmos_legends.txt", ansi.Strip(cosmosGoldenModel(80).renderCosmosPanel(80, 9))+"\n"+
		ansi.Strip(cosmosClassicGoldenModel(80).renderCosmosPanel(80, 9))+"\n"+
		ansi.Strip(cosmosGoldenModel(80).renderCosmosPanel(60, 9)))
}

// No cosmos key is silent on an empty sky: a refusal names itself; o and n still act.
func TestCosmosKeysNeverGoSilent(t *testing.T) {
	empty := func() Model {
		model := NewModel(fixtureSnapshot(80))
		model.tab = TabCosmos
		return model
	}
	for _, key := range []tea.KeyPressMsg{
		specialKey(tea.KeyUp), specialKey(tea.KeyDown), specialKey(tea.KeyEnter), printableKey(' '),
		printableKey('s'), printableKey('['), printableKey(']'), printableKey('{'), printableKey('}'),
	} {
		t.Run(key.String(), func(t *testing.T) {
			check(t, press(t, empty(), key).cosmosStatus != "", "key %q on an empty sky went silent", key.String())
		})
	}
	before := empty().classicSky
	check(t, press(t, empty(), printableKey('o')).classicSky != before, "o on an empty sky did not toggle classicSky")
	scrubbed := empty()
	scrubbed.cosmosPast = &compose.CosmosGraph{}
	scrubbed.cosmosViewNS = scrubbed.cosmosNowNS - int64(5*time.Minute)
	check(
		t,
		press(t, scrubbed, printableKey('n')).cosmosPast == nil,
		"n on a scrubbed empty sky did not return to live",
	)
}

// A live split row (socket, no ID) joins its node back to the row, opens on enter and is no ghost.
func TestNavigatorEnterOpensALiveSplitRowWithNoPaneID(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	split := snapshot.Rows[2]
	check(t, split.Kind == compose.LiveSplit && split.ID == "" && split.Socket != "",
		"setup: fixture row 2 must be a LiveSplit with a socket and no ID: %#v", split)
	model := cosmosTab(snapshot, false, say(fleetdb.KindCall, 0, snapshot.Rows[0], split, "hello split"))
	node, found := cosmosNodeByKey(model.cosmos, "chat:pane:"+split.Socket+"\t")
	check(t, found, "setup: the split row never resolved into a node: %#v", model.cosmos.Nodes)
	wantRowKey := compose.RowKey(split)
	check(t, node.RowKey != "" && node.RowKey == wantRowKey, "split node RowKey = %q, want %q", node.RowKey, wantRowKey)

	model.cosmosSelected = node.Key
	opened, cmd := applyKey(t, model, specialKey(tea.KeyEnter))
	check(t, cmd != nil, "enter on a live split row returned no command")
	_, quit := cmd().(tea.QuitMsg)
	check(t, quit, "enter on a live split row did not quit: %#v", cmd())
	result := opened.Result()
	check(t, result.Kind == OutcomeSelected && compose.RowKey(result.Row) == wantRowKey,
		"Result() = %#v, want OutcomeSelected with %q", result, wantRowKey)
	hud := model.cosmosSelectionHUD()
	check(t, !strings.Contains(hud, "ghost"), "a live split row's HUD read as a ghost: %q", hud)
}

// The HUD's suffix follows !Live or Dead: an idle resumable chat is not shown as running.
func TestCosmosSelectionHUDNamesAllFourLifecycleStates(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	rows := snapshot.Rows
	model := cosmosTab(snapshot, false,
		say(fleetdb.KindCall, 0, rows[0], rows[1], "live and running"),
		say(fleetdb.KindCall, 0, rows[4], compose.Row{Name: "resumable reply"}, "from a resumable row"))
	check(t, rows[3].Killed, "setup: fixture row 3 must be Killed")
	check(t, rows[4].Socket == "", "setup: fixture row 4 must carry no socket")
	// Ghost and killed nodes are appended by hand: a Dead node never seen alive is dropped on first sight.
	model.cosmos.Nodes = append(model.cosmos.Nodes, named("ghost", ""), compose.CosmosNode{
		Key: "chat:id:" + rows[3].ID, Label: resolve.Named(rows[3].Name),
		RowKey: compose.RowKey(rows[3]), Killed: true, Dead: true, Live: rows[3].Socket != "",
	})
	for _, test := range []struct{ name, key, want string }{
		{"ghost", "chat:name:ghost", "▸ ghost · unknown engine · ⋆ unknown · in 0 · out 0 · ghost"},
		{"killed", "chat:id:" + rows[3].ID, "▸ Agent 界面 needle 列对齐测试名字 · unknown engine · ⋆ unknown · in 0 · out 0 · killed"},
		{"resolved, not killed, no socket", "chat:id:" + rows[4].ID, "▸ Resume Claude · claude · ⋆ beta · in 0 · out 1 · 08:00:00 \"from a resumable row\" · not running"},
		{"live and running: no suffix", "chat:id:" + rows[1].ID, "▸ RR · codex · ⋆ alpha · in 1 · out 0 · 08:00:00 \"live and running\""},
	} {
		selected := model
		selected.cosmosSelected = test.key
		same(t, test.name, selected.cosmosSelectionHUD(), test.want)
	}
}

// Under --no-sky no tick runs, so cosmosNowNS must adopt the refresh snapshot's clock.
func TestNoSkyChronoscopeClockTracksTheRefreshSnapshot(t *testing.T) {
	model := ledger(cosmosGoldenModel(80))
	check(t, !model.skyEnabled, "setup: cosmosGoldenModel is expected to be --no-sky")
	refresh := func(model Model, nowNS int64) Model {
		snapshot := cosmosGoldenSnapshot(80, true)
		snapshot.NowNS = nowNS
		snapshot.Cosmos = compose.BuildCosmos(snapshot.Rows, cosmosGoldenEvents(nowNS, snapshot.Rows), nowNS, false)
		return send(model, RefreshMsg{Snapshot: snapshot})
	}
	later := model.cosmosNowNS + int64(20*time.Minute)

	refreshed := refresh(model, later)
	same(t, "cosmosNowNS after a live refresh", refreshed.cosmosNowNS, later)
	same(t, "cosmosViewNS after a live refresh", refreshed.cosmosViewNS, later)
	same(t, "cosmosViewNS after [", press(t, refreshed, printableKey('[')).cosmosViewNS, later-int64(cosmosScrubFine))
	same(t, "cosmosNowNS after an older snapshot", refresh(refreshed, later-int64(5*time.Minute)).cosmosNowNS, later)

	replaying := press(t, model, printableKey('['))
	check(t, replaying.cosmosPast != nil, "setup: [ did not enter replay")
	during := refresh(replaying, later)
	same(t, "cosmosNowNS while replaying", during.cosmosNowNS, later)
	same(t, "playhead while replaying", during.cosmosViewNS, replaying.cosmosViewNS)
}

// The compact fallback narrows to the focused system, as the full panel does.
func TestRenderCompactCosmosFocusFiltersEdgesToTheSystem(t *testing.T) {
	model := cosmosTestModel(19, true)
	alpha, beta := talk("chat:name:Aone", "chat:name:Atwo"), talk("chat:name:Bone", "chat:name:Btwo")
	alpha.LastMessage, beta.LastMessage = "alpha chatter", "beta chatter"
	model.cosmos = compose.CosmosGraph{
		Nodes: []compose.CosmosNode{
			named("Aone", "alpha"),
			named("Atwo", "alpha"),
			named("Bone", "beta"),
			named("Btwo", "beta"),
		},
		Edges: []compose.CosmosEdge{alpha, beta},
	}
	model.cosmosFocus = "alpha"
	same(
		t,
		"compact panel",
		ansi.Strip(model.renderCosmosPanel(19, 7)),
		"╭─ cosmos ────────╮\n│⌖ alpha          │\n│Aone → Atwo      │\n│alpha chatter    │\n│                 │\n│                 │\n╰─────────────────╯",
	)
}

// The spotlight also dims the sky-only passes: the comet's head burst and the arrival shockwave.
func TestNavigatorSpotlightDimsTheCometBurstAndShockwaveRing(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	snapshot.NoSky = false
	rows := snapshot.Rows
	model := cosmosTab(snapshot, false,
		say(fleetdb.KindCall, 10*time.Minute, rows[0], rows[1], "old: gives the selection its own node"),
		say(fleetdb.KindCall, 300*time.Millisecond, rows[4], rows[5], "mid-comet, not the selection's"))
	selectedKey := "chat:id:" + rows[0].ID
	graph := model.cosmos
	now := time.Unix(0, model.cosmosNowNS)
	frame := layoutOf(model, NewCanvas(114, 22), graph, now)
	var edge compose.CosmosEdge
	found := false
	for _, candidate := range graph.Edges {
		if candidate.From != selectedKey && candidate.To != selectedKey {
			edge, found = candidate, true
		}
	}
	check(t, found, "setup: expected an edge that does not touch the selection: %#v", graph.Edges)

	baseline := drawn(model, graph, now)
	selected := model
	selected.cosmosSelected = selectedKey
	spotlighted := drawn(selected, graph, now)
	dims := func(name string, col, row, radius int) {
		t.Helper()
		sum := func(canvas *Canvas) float64 {
			total := 0.0
			for dy := -radius; dy <= radius; dy++ {
				for dx := -radius; dx <= radius; dx++ {
					x, y := col+dx, row+dy
					if x >= 0 && y >= 0 && x < canvas.Cols && y < canvas.Rows {
						total += canvas.dotLuma[y*canvas.Cols+x]
					}
				}
			}
			return total
		}
		before, after := sum(baseline), sum(spotlighted)
		check(t, before > 0, "setup: no light near the %s at col=%d row=%d", name, col, row)
		check(t, after < before, "%s was not dimmed: baseline=%v spotlighted=%v", name, before, after)
	}

	progress := ease(float64(now.Sub(time.Unix(0, edge.LastNS))) / float64(cosmosCometDuration(edge.Kind)))
	rail := cosmosEdgeRail(frame.points[edge.From], frame.points[edge.To], frame.cx, frame.cy)
	hx, hy := BezierPoint(rail.x0, rail.y0, rail.cpx, rail.cpy, rail.x1, rail.y1, progress)
	dims("comet head burst", int(hx)/2, int(hy)/4, 1)
	point, ok := frame.points[edge.To]
	check(t, ok, "setup: no seated point for the comet's receiver")
	dims("arrival shockwave ring", int(point.x)/2, int(point.y)/4, 3)
}

// The compact panel names its empty state as the full one does and stays within its height.
func TestRenderCompactCosmosEmptyStatesAndHeightBound(t *testing.T) {
	t.Run("replay before the first event names the moment, not \"yet\"", func(t *testing.T) {
		pressed := press(t, sampled(cosmosGoldenModel(80), []fleetdb.CommsEvent{}), printableKey('['))
		text := ansi.Strip(pressed.renderCosmosPanel(80, 7)) // height < 8 forces the compact panel
		has(t, text, "no chat traffic recorded before "+time.Unix(0, pressed.cosmosViewNS).Format("15:04:05"))
		check(t, !strings.Contains(text, "recorded yet"), "compact replay read as a never-sampled ledger: %q", text)
	})
	t.Run("a focused system with no chats at this moment names itself", func(t *testing.T) {
		model := cosmosTestModel(19, true)
		model.cosmos = compose.CosmosGraph{Nodes: []compose.CosmosNode{named("Bone", "beta")}}
		model.cosmosFocus = "alpha"
		same(
			t,
			"compact panel",
			ansi.Strip(model.renderCosmosPanel(80, 7)),
			"╭─ cosmos ─────────────────────────────────────────────────────────────────────╮\n│⌖ alpha                                                                       │\n│⌖ alpha has no chats at this moment                                           │\n│s cycles systems · n returns to now                                           │\n│                                                                              │\n│                                                                              │\n╰──────────────────────────────────────────────────────────────────────────────╯",
		)
	})
	t.Run("never exceeds innerHeight lines", func(t *testing.T) {
		model := cosmosTestModel(19, true)
		model.cosmos = compose.CosmosGraph{}
		for i := range 10 {
			from, to := named("from-"+string(rune('a'+i)), "alpha"), named("to-"+string(rune('a'+i)), "alpha")
			edge := talk(from.Key, to.Key)
			edge.LastNS -= int64(i) * int64(time.Second)
			edge.LastMessage = "message"
			model.cosmos.Nodes = append(model.cosmos.Nodes, from, to)
			model.cosmos.Edges = append(model.cosmos.Edges, edge)
		}
		lines := strings.Split(model.renderCosmosPanel(19, 7), "\n")
		check(t, len(lines) == 7, "panel = %d lines for height 7, want 7: %#v", len(lines), lines)
	})
}

// A moon of a moon takes its parent's seat whatever order the graph lists them in.
func TestCosmosMoonOfMoonSeedsFromParentRegardlessOfNodeOrder(t *testing.T) {
	model := cosmosTestModel(120, true)
	parent := "chat:id:11111111-1111-4111-8111-111111111111"
	node, _ := cosmosNodeByKey(model.cosmos, parent)
	moonB, moonC := named("moon-b", node.Home), named("moon-c", node.Home)
	model.cosmos.Nodes = append(model.cosmos.Nodes, moonC, moonB) // child listed first on purpose
	for _, edge := range [][2]string{{parent, moonB.Key}, {moonB.Key, moonC.Key}} {
		model.cosmos.Edges = append(model.cosmos.Edges,
			compose.CosmosEdge{From: edge[0], To: edge[1], Kind: fleetdb.KindSpawn, LastNS: fixtureNowNS})
	}
	model.mergeCosmosSeats()
	seatB, seatC := model.cosmosSeats[moonB.Key], model.cosmosSeats[moonC.Key]
	check(t, seatB != nil && seatC != nil, "setup: expected seats for both moons: B=%#v C=%#v", seatB, seatC)
	check(
		t,
		seatC.Target == seatB.Target && seatC.RingTarget == seatB.RingTarget,
		"moon-of-moon seat = {%v %v}, want its parent's {%v %v}",
		seatC.Target,
		seatC.RingTarget,
		seatB.Target,
		seatB.RingTarget,
	)
}

// A star's temperature: traffic up to the hot ceiling, else the ember of its last message cooling.
func TestCosmosStarTemperatureCoolsFromLastMessageNotJustTrafficCount(t *testing.T) {
	const now = int64(10 * time.Hour)
	for _, test := range []struct {
		name string
		star compose.CosmosStar
		want float64
	}{
		{"no traffic, no last message: stone cold", compose.CosmosStar{}, 0},
		{"traffic at the hot ceiling: white-hot", compose.CosmosStar{TrafficHour: cosmosHotTraffic}, 1},
		{"idle but just talked: the ember floor", compose.CosmosStar{LastNS: now}, cosmosEmber},
		{"idle one cooling interval: decayed by 1/e", compose.CosmosStar{LastNS: now - int64(cosmosCooling)}, cosmosEmber / math.E},
		{"viewed before it ever spoke: no future ember", compose.CosmosStar{LastNS: now + int64(time.Hour)}, 0},
	} {
		got := cosmosStarTemperature(test.star, now)
		check(t, math.Abs(got-test.want) <= 0.0001, "%s: temperature = %v, want %v", test.name, got, test.want)
	}
}
