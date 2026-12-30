package mockengine

import (
	"strings"
	"testing"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

func TestOMPTUITurnRenameAndCompact(t *testing.T) {
	fix := newFixture(t)
	fix.write(Scenario{Pane: ompShapes, Steps: []Step{{Type: StepTurn, Reply: "first reply", BusyMS: 600}}})
	session := fix.startTUI("omp", []string{"--session-id", fixtureOMPSession}, nil)
	session.see(ompShapes.Composer)
	if path, err := transcript.FindOMPSession([]string{fix.ompRoot()}, fixtureOMPSession); path != "" || err != nil {
		t.Errorf("a session nobody answered yet has the file %q, %v; omp writes it at the first reply", path, err)
	}
	session.typeLine("prove the bound")
	session.waitFrame("pfm busy row", func(frame string) bool { return pfmcall.IsBusyFor(pfmengine.OMP, frame) })
	fix.next(600 * time.Millisecond)
	session.waitFrame("idle reply", func(frame string) bool {
		return strings.Contains(frame, "⏺ first reply") && !pfmcall.IsBusyFor(pfmengine.OMP, frame)
	})
	path := fix.ompFile(fixtureOMPSession)
	session.typeLine("/rename Garden bound")
	session.ask(`mock-engine: {"type":"turn","reply":"second reply"}`, "⏺ second reply")
	head, err := transcript.ReadOMPHead(path)
	if err != nil || head.Title != "Garden bound" || !head.UserTitle {
		t.Errorf("head after /rename = %+v, %v", head, err)
	}
	session.typeLine("/compact")
	session.see(ompShapes.Compacted)
	session.typeLine("/exit")
	session.wantExit(0)
	if got := fix.ompSays(fixtureOMPSession); !strings.HasSuffix(got, "A second reply\nS FIXTURE summary") {
		t.Errorf("session says %q, want it to end on the compaction", got)
	}
}
