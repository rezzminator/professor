package chatrouter

import (
	"context"
	"fmt"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// TestBusySessionsReadsCrosschatsState: only a busy chat with a session is
// named, and a listing that cannot be had is an error beside no set.
func TestBusySessionsReadsCrosschatsState(t *testing.T) {
	for _, row := range []struct {
		name   string
		answer FakeAnswer
		want   string
	}{
		{
			name: "rows", answer: FakeAnswer{JSON: map[string]any{"chats": []any{
				map[string]any{"session_id": "s-busy", "state": "busy"},
				map[string]any{"session_id": "s-idle", "state": "idle"},
				map[string]any{"session_id": "s-waits", "state": "waiting"},
				map[string]any{"session_id": "", "state": "busy"},
			}}},
			want: "map[s-busy:{}] <nil>",
		},
		{name: "none", answer: FakeAnswer{JSON: map[string]any{"chats": []any{}}}, want: "map[] <nil>"},
		{
			name: "refused", answer: FakeAnswer{Exit: 1, Text: "crosschat: ls: registry locked", Failed: true},
			want: "map[] ls: registry locked",
		},
		{
			name: "not a listing", answer: FakeAnswer{JSON: "x"},
			want: "map[] read crosschat ls --json: json: cannot unmarshal string into Go value of type " +
				`struct { Chats []struct { SessionID string "json:\"session_id\""; State string "json:\"state\"" } "json:\"chats\"" }`,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			verbs, _ := over(t, &pfmconfig.Runtime{}, row.answer)
			busy, err := verbs.BusySessions(context.Background())
			if got := fmt.Sprintf("%v %v", busy, err); got != row.want {
				t.Fatalf("BusySessions = %s\nwant %s", got, row.want)
			}
			if err != nil && busy != nil {
				t.Fatalf("a failed listing returned a set: %v", busy)
			}
		})
	}
}
