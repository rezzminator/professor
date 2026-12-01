package deps

import "testing"

func TestCappedBufferKeepsTheFirstLimitBytesAndTakesEveryWrite(t *testing.T) {
	for _, row := range []struct {
		name   string
		limit  int
		writes []string
		want   string
	}{
		{name: "no limit keeps all", limit: 0, writes: []string{"abc", "def"}, want: "abcdef"},
		{name: "under the limit", limit: 4, writes: []string{"abc"}, want: "abc"},
		{name: "at the limit", limit: 3, writes: []string{"abc"}, want: "abc"},
		{name: "one past the limit", limit: 3, writes: []string{"ab", "cd"}, want: "abc"},
		{name: "after the limit", limit: 3, writes: []string{"abc", "def"}, want: "abc"},
	} {
		t.Run(row.name, func(t *testing.T) {
			buffer := cappedBuffer{limit: row.limit}
			for _, chunk := range row.writes {
				if taken, err := buffer.Write([]byte(chunk)); taken != len(chunk) || err != nil {
					t.Fatalf("Write(%q) = %d, %v; want %d, nil", chunk, taken, err, len(chunk))
				}
			}
			if got := buffer.String(); got != row.want {
				t.Fatalf("kept %q, want %q", got, row.want)
			}
		})
	}
}
