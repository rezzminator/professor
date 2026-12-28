package chatrouter

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// Every tmux server is asked before any has answered, each once, and one that fails is named once however
// many chats it holds.
func TestChatsAsksEveryTmuxServerOnceAndAtOnce(t *testing.T) {
	var chats []any
	for _, row := range [][2]string{{"a", "/run/cc-1:%0"}, {"b", "/run/cc-2:%0"}, {"c", "/run/cc-2:%1"}, {"d", "/run/cc-3:%0"}} {
		chats = append(chats, map[string]any{"name": row[0], "state": "idle", "terminal": "tmux:" + row[1]})
	}
	verbs, _ := over(t, acting(t), FakeAnswer{JSON: map[string]any{"chats": chats}})
	asked, answer := make(chan string, 8), make(chan struct{})
	verbs.Panes = func(_ context.Context, socket string) (map[string]PaneFacts, error) {
		asked <- socket
		<-answer
		if socket == "/run/cc-2" {
			return nil, errors.New("refused")
		}
		return map[string]PaneFacts{"%0": {Session: "s of " + socket}}, nil
	}
	done := make(chan Chats, 1)
	go func() {
		listed, err := verbs.Chats(context.WithoutCancel(t.Context()), ChatsRequest{})
		if err != nil {
			t.Error(err)
		}
		done <- listed
	}()
	var sockets []string
	for range 3 {
		socket, _ := testwait.Receive(t, "every tmux server asked while none has answered", asked)
		sockets = append(sockets, socket)
	}
	close(answer)
	listed, _ := testwait.Receive(t, "Chats answered", done)
	slices.Sort(sockets)
	var rows []string
	for index := range listed.Rows {
		rows = append(rows, listed.Rows[index].Name+" "+listed.Rows[index].Session)
	}
	if want := []string{"/run/cc-1", "/run/cc-2", "/run/cc-3"}; !slices.Equal(sockets, want) || len(asked) != 0 {
		t.Errorf("asked %q and %d more; want %q", sockets, len(asked), want)
	}
	if want := []string{"a s of /run/cc-1", "b cc-2", "c cc-2", "d s of /run/cc-3"}; !slices.Equal(rows, want) {
		t.Errorf("rows %q; want %q", rows, want)
	}
	if want := []string{"read the tmux session of b: refused"}; !slices.Equal(listed.Warnings, want) {
		t.Errorf("warnings %q; want %q", listed.Warnings, want)
	}
}
