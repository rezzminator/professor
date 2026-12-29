package chatmemory

import (
	"testing"
	"time"
)

// A young process is read at each doubling of its age, at youngAge for the last time, and then no more.
func TestAYoungProcessIsReadForTheLastTimeAtYoungAge(t *testing.T) {
	since := time.Unix(1000, 0)
	for _, test := range []struct{ age, next time.Duration }{
		{4 * time.Second, 8 * time.Second},
		{8 * time.Second, youngAge},
		{youngAge - 1, youngAge},
		{youngAge, 0},
		{youngAge + time.Second, 0},
	} {
		var want time.Time
		if test.next != 0 {
			want = since.Add(test.next)
		}
		if got := (youth{since, since}).read(since.Add(test.age)).due; !got.Equal(want) {
			t.Fatalf("read at %s: due %s, want %s", test.age, got, want)
		}
	}
}
