package mcpserv

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestNewLaunchArgsAccount(t *testing.T) {
	dir := t.TempDir()
	claudeCaller := callerIdentity{valid: true, row: ChatRow{Engine: pfmengine.Claude, Account: 2}}
	for _, test := range []struct {
		name   string
		input  NewInput
		caller callerIdentity
		want   []string
	}{
		{
			name:   "caller's account on the caller's engine",
			input:  NewInput{CWD: dir},
			caller: claudeCaller,
			want:   []string{"--engine", "cc", "--cwd", dir, "--account", "2"},
		},
		{
			name:   "caller's engine named explicitly",
			input:  NewInput{Engine: "cc"},
			caller: claudeCaller,
			want:   []string{"--engine", "cc", "--cwd", dir, "--account", "2"},
		},
		{
			name:   "explicit account wins",
			input:  NewInput{Account: 3},
			caller: claudeCaller,
			want:   []string{"--engine", "cc", "--cwd", dir, "--account", "3"},
		},
		{
			name:   "another engine leaves the pick to pfm",
			input:  NewInput{Engine: "cx"},
			caller: claudeCaller,
			want:   []string{"--engine", "cx", "--cwd", dir},
		},
		{
			name:   "caller without an account",
			caller: callerIdentity{valid: true, row: ChatRow{Engine: pfmengine.Claude}},
			want:   []string{"--engine", "cc", "--cwd", dir},
		},
		{
			name: "no caller",
			want: []string{"--cwd", dir},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, note := newLaunchArgs(test.input, test.caller, dir)
			if !reflect.DeepEqual(got, test.want) || note != "" {
				t.Fatalf("newLaunchArgs = %q, note %q; want %q", got, note, test.want)
			}
		})
	}
}

// TestChatOpenTellsWhereTheChatLives: open asks the verb layer for the target as given, by the door of a
// caller with no terminal, and its message is all that caller reads of the chat. A chat nothing answers to is
// a receipt, never an "ok" with nothing behind it; a verb layer that could not look is a tool error.
func TestChatOpenTellsWhereTheChatLives(t *testing.T) {
	setupBackendPaths(t)
	inTmux := chat.CallTarget{Backend: "tmux", SocketPath: "/run/tmux/cc-1-2-3", Pane: "%0"}
	for _, test := range []struct {
		name    string
		opened  chatrouter.Opened
		err     error
		want    ActionOutput
		wantErr string
	}{
		{
			name: "live", opened: chatrouter.Opened{Name: "w1", Seat: inTmux},
			want: ActionOutput{Status: "ok", Message: "live w1 on socket cc-1-2-3"},
		},
		{
			name: "a background agent", opened: chatrouter.Opened{Name: "w1", Agent: true},
			want: ActionOutput{
				Status:  "ok",
				Message: "w1 runs as a Claude background agent, in no terminal; a person opens it with pfm chat open w1",
			},
		},
		{
			name: "started in Herdr with a warning",
			opened: chatrouter.Opened{
				Name: "w1", Started: true, Warnings: []string{"no fleet prompt"},
				Seat: chat.CallTarget{Backend: "herdr", SocketPath: "/run/herdr.sock", Pane: "term_1"},
			},
			want: ActionOutput{
				Status:  "ok",
				Message: "opened w1 on socket /run/herdr.sock — w1 lives in Herdr pane term_1 (/run/herdr.sock) — WARNING: no fleet prompt",
			},
		},
		{
			name: "no such chat", err: chat.Refusal{Status: "not_found", Code: 4, Message: `no chat named "w1"`},
			want: ActionOutput{Status: "not_found", Code: 4, Message: `no chat named "w1"`},
		},
		{
			name: "could not look", err: errors.New("crosschat is not usable"), wantErr: "open: crosschat is not usable",
			want: ActionOutput{Status: "error", Code: 1, Message: "crosschat is not usable"},
		},
		{
			name: "a coded lookup failure", err: chat.LookupFailed(errors.New("crosschat is not usable")),
			wantErr: "open: crosschat is not usable",
			want:    ActionOutput{Status: "error", Code: 2, Message: "crosschat is not usable"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			verbs := &fakeChatVerbs{opened: test.opened, openErr: test.err}
			service := newService("test", &backend{chat: verbs, paths: paths.Values{TmuxDir: t.TempDir()}})
			_, output, err := service.chatOpen(context.Background(), nil, TargetInput{Target: "w1"})
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if output != test.want || gotErr != test.wantErr ||
				!reflect.DeepEqual(verbs.opens, []string{"mcp.open w1"}) {
				t.Fatalf("open = %+v, %q, asked %q; want %+v, %q", output, gotErr, verbs.opens, test.want, test.wantErr)
			}
		})
	}
}
