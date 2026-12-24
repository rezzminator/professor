package call

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/index"
)

// A transcript names a chat only where every row any chat holds is that one's.
func TestOpenCodeShownByNamesOneChatOrNone(t *testing.T) {
	const long = "sort the drawer of the left cabinet"
	const short = "abcdefghijklmnopqrstuvwx" // openCodeEvidence letters
	texts := map[string][]index.OpenCodeText{
		"a": {
			{User: true, Text: "status?"},
			{User: true, Text: long + " by colour"},
			{Text: "The **left** drawer holds forty screws."},
		},
		"b": {{User: true, Text: "status?"}, {User: true, Text: long + " by size"}, {Text: "short answer"}},
		"c": nil,
		"d": {{Text: short}},
	}
	for _, tc := range []struct{ name, transcript, want, only string }{
		{name: "nothing said"},
		{name: "a prompt of both", transcript: "\n┃  status?"},
		{name: "a whole prompt over two rows", transcript: "\n┃  sort the drawer of the left\n┃  cabinet by colour", want: "a"},
		{name: "a prompt's part that both hold", transcript: "\n┃  " + long},
		{name: "a prompt's end cut off at the top", transcript: "┃  the left cabinet by size", want: ""},
		{name: "a long enough end at the top", transcript: "┃  drawer of the left cabinet by size", want: "b"},
		{name: "an answer's row, its markup drawn", transcript: "  The left drawer holds forty screws.", want: "a"},
		{name: "an answer's row too short to tell", transcript: "  short answer"},
		{name: "rows of each", transcript: "\n┃  " + long + " by size\n\n  The left drawer holds forty screws."},
		{name: "a row of neither beside one's", transcript: "\n┃  $ make test --with every flag\n\n┃  " + long + " by size", want: "b"},
		{name: "a short end at the top that is a whole prompt", transcript: "┃  status?", only: "a"},
		{name: "one chat alone, none of its rows shown", transcript: "\n┃  wash the floor", only: "a"},
		{name: "a row one letter short of telling", transcript: "  " + short[:23]},
		{name: "a row just long enough to tell", transcript: "  " + short, want: "d"},
	} {
		held := texts
		if tc.only != "" {
			held = map[string][]index.OpenCodeText{tc.only: texts[tc.only]}
		}
		if got := openCodeShownBy(tc.transcript, held); got != tc.want {
			t.Errorf("%s: shown = %q, want %q", tc.name, got, tc.want)
		}
	}
}
