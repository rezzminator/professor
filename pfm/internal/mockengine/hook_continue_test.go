package mockengine

import (
	"slices"
	"testing"
)

// The jail tests see one Stop hook answer; several answer at one turn's end, and one turn answers them all.
func TestStopAnswersQueueTheTurnThatGoesOn(t *testing.T) {
	block := func(reason string) hookAnswer { return hookAnswer{Decision: "block", Reason: reason} }
	const mail, plain = `mock-engine: {"type":"turn"}`, "run the tests"
	for _, row := range []struct {
		name     string
		answers  []hookAnswer
		blocks   int // in a row before these answers
		told     string
		unplayed []string
		after    int
	}{
		{"none blocks", []hookAnswer{{}, {exitCode: 1, stderr: "broken"}}, 3, "", nil, 0},
		{"a plain reason is a turn", []hookAnswer{{}, block(plain)}, 0, plain, []string{plain}, 1},
		{"a second plain reason is the same turn", []hookAnswer{block(plain), block("lint")}, 0, plain + "\n-----\nlint", []string{plain}, 1},
		{"a message behind another hook's reason", []hookAnswer{block(plain), block(mail)}, 0, plain + "\n-----\n" + mail, []string{plain, mail}, 1},
		{"the eighth block in a row", []hookAnswer{block(mail)}, 7, mail, []string{mail}, 8},
		{"the ninth block in a row", []hookAnswer{block(mail)}, 8, "", nil, 0},
	} {
		proc := &process{stopBlocks: row.blocks}
		told := proc.goOn(row.answers)
		if told != row.told || !slices.Equal(proc.unplayed, row.unplayed) || proc.stopBlocks != row.after {
			t.Errorf("%s: told %q, queued %q, %d blocks in a row; want %q, %q, %d",
				row.name, told, proc.unplayed, proc.stopBlocks, row.told, row.unplayed, row.after)
		}
	}
}
