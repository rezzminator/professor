package tmux

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestFormatSplit: both tmux separator spellings at every call site's arity,
// also inside field content; degenerate records and the split cap stay stable.
func TestFormatSplit(t *testing.T) {
	type row struct {
		name  string
		line  string
		count int
		want  []string
	}
	rows := []row{
		{
			"an escaped spelling inside content separates",
			"title" + Escaped + "with-content" + Escaped + "socket", 3,
			[]string{"title", "with-content", "socket"},
		},
		{"an empty line is one empty field", "", 3, []string{""}},
		{"a single field stays single", "only", 3, []string{"only"}},
		{
			"separators past count stay in the final field",
			strings.Join([]string{"one", "two", "three", "four"}, Separator), 3,
			[]string{"one", "two", "three" + Separator + "four"},
		},
	}
	for _, separator := range []string{Escaped, Separator} {
		for _, count := range []int{10, 6, 5, 4, 3} {
			want := make([]string, count)
			for i := range want {
				want[i] = fmt.Sprintf("field-%d", i+1)
			}
			name := fmt.Sprintf("%q/%d fields", separator, count)
			rows = append(rows, row{name, strings.Join(want, separator), count, want})
		}
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatSplit(tc.line, tc.count); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("FormatSplit(%q, %d) = %#v, want %#v", tc.line, tc.count, got, tc.want)
			}
		})
	}
}
