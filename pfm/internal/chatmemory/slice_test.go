package chatmemory

import (
	"context"
	"testing"
)

// Only the chats' own weight is taken back: one set by someone else stays, and a slice with none is let be.
func TestOnlyTheChatsWeightIsTakenOffTheSlice(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		calls               int
	}{
		{"the chats' weight", "1000", "100", 1},
		{"another weight", "999", "999", 0},
		{"the default", "100", "100", 0},
		{"no weight to read", "", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newHost(t, 1)
			if tc.before != "" {
				host.write(scopeFiles("")+"cpu.weight", tc.before+"\n")
			}
			if err := unweighSlice(context.Background(), host.runner, host.groups, testUID); err != nil {
				t.Fatal(err)
			}
			if len(host.calls) != tc.calls {
				t.Fatalf("calls = %q, want %d", host.calls, tc.calls)
			}
			if tc.after != "" {
				if got := host.read(scopeFiles("") + "cpu.weight"); got != tc.after {
					t.Fatalf("weight = %s, want %s", got, tc.after)
				}
			}
		})
	}
}
