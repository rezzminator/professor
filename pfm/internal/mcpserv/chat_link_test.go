package mcpserv

import (
	"context"
	"errors"
	"io"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/link"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

type dispatched struct {
	stdout, stderr string
	code           int
}

// linkedService answers every dispatched argv with answer and records them.
func linkedService(answer dispatched) (*Service, *[][]string) {
	argvs := &[][]string{}
	return &Service{backend: &backend{
		links: config.LinkConfig{Self: "mac", Links: map[string]config.Link{"devbox": {Host: "devbox"}}},
		dispatch: func(_ context.Context, args []string, stdout, stderr io.Writer) int {
			*argvs = append(*argvs, args)
			_, _ = io.WriteString(stdout, answer.stdout)
			_, _ = io.WriteString(stderr, answer.stderr)
			return answer.code
		},
	}}, argvs
}

func TestChatToolsCrossALink(t *testing.T) {
	t.Parallel()
	timeout := 30
	rows := []struct {
		name      string
		answer    dispatched
		run       func(*Service) (any, error)
		want      any
		wantArgv  []string
		wantError bool
	}{
		{
			name:   "last",
			answer: dispatched{stdout: "all green\n"},
			run: func(s *Service) (any, error) {
				_, out, err := s.chatLast(context.Background(), nil, LastInput{Target: "devbox:builder"})
				return out, err
			},
			want:     LastOutput{Target: "devbox:builder", Text: "all green"},
			wantArgv: []string{"chat", "last", "devbox:builder"},
		},
		{
			name:   "last of a chat that is not there",
			answer: dispatched{code: 4, stderr: "pfm chat last: no such chat \"ghost\"\n"},
			run: func(s *Service) (any, error) {
				_, out, err := s.chatLast(context.Background(), nil, LastInput{Target: "devbox:ghost"})
				return out, err
			},
			want: LastOutput{
				Target:  "devbox:ghost",
				Status:  statusNotFound,
				Code:    chat.CodeUnknown,
				Message: "no such chat \"ghost\"",
			},
			wantArgv: []string{"chat", "last", "devbox:ghost"},
		},
		{
			name:   "status",
			answer: dispatched{stdout: `{"name":"builder","state":"idle","idle_seconds":7,"engine":"claude"}` + "\n"},
			run: func(s *Service) (any, error) {
				_, out, err := s.chatStatus(
					context.Background(),
					nil,
					StatusInput{Target: "devbox:builder", Summary: true},
				)
				return out, err
			},
			want:     StatusOutput{Name: "builder", State: "idle", IdleSeconds: 7, Engine: "claude"},
			wantArgv: []string{"chat", "status", "--json", "--summary", "devbox:builder"},
		},
		{
			name: "status of a dead chat keeps its state and exit code",
			answer: dispatched{
				code:   3,
				stdout: `{"name":"builder","state":"dead","idle_seconds":0,"engine":"claude"}` + "\n",
			},
			run: func(s *Service) (any, error) {
				_, out, err := s.chatStatus(context.Background(), nil, StatusInput{Target: "devbox:builder"})
				return out, err
			},
			want:     StatusOutput{Name: "builder", State: "dead", Engine: "claude", Code: 3},
			wantArgv: []string{"chat", "status", "--json", "devbox:builder"},
		},
		{
			name:   "call",
			answer: dispatched{stdout: "delivered to builder\n"},
			run: func(s *Service) (any, error) {
				out, err := s.callOne(context.Background(), nil, callerIdentity{}, "devbox:builder",
					CallInput{Message: "hi", ForceNow: true, Then: []string{"next"}})
				return out, err
			},
			want:     CallDelivery{Status: "delivered", Message: "delivered to builder"},
			wantArgv: []string{"chat", "call", "--force-now", "--then", "next", "devbox:builder", "hi"},
		},
		{
			name:   "call not delivered",
			answer: dispatched{code: 6, stderr: "pfm chat call: blocked at folder-trust\n"},
			run: func(s *Service) (any, error) {
				return s.callOne(
					context.Background(),
					nil,
					callerIdentity{},
					"devbox:builder",
					CallInput{Message: "hi"},
				)
			},
			want: CallDelivery{
				Status:  "undelivered",
				Code:    chat.CodeUndelivered,
				Message: "blocked at folder-trust",
			},
			wantArgv: []string{"chat", "call", "devbox:builder", "hi"},
		},
		{
			name:   "new with its wait",
			answer: dispatched{stdout: "pong\n"},
			run: func(s *Service) (any, error) {
				_, out, err := s.chatNew(context.Background(), nil, NewInput{
					Name: "devbox:probe", CWD: "/srv/x", Engine: "cc", Prompt: "ping", Await: true, Timeout: &timeout,
				})
				return out, err
			},
			want: ActionOutput{Status: "ok", Message: "pong"},
			wantArgv: []string{
				"chat", "new", "--name", "devbox:probe", "--engine", "cc", "--cwd", "/srv/x",
				"--await", "--timeout", "30", "ping",
			},
		},
		{
			name:   "open",
			answer: dispatched{stdout: "'ssh' '-t' '--' 'devbox' 'pfm chat open builder'\n"},
			run: func(s *Service) (any, error) {
				_, out, err := s.chatOpen(context.Background(), nil, TargetInput{Target: "devbox:builder"})
				return out, err
			},
			want:     ActionOutput{Status: "ok", Message: "'ssh' '-t' '--' 'devbox' 'pfm chat open builder'"},
			wantArgv: []string{"chat", "open", "devbox:builder"},
		},
		{
			name:   "kill",
			answer: dispatched{stdout: "killed probe\n"},
			run: func(s *Service) (any, error) {
				_, out, err := s.chatKill(context.Background(), nil, KillInput{Target: "devbox:probe", Exit: true})
				return out, err
			},
			want:     ActionOutput{Status: "ok", Message: "killed probe"},
			wantArgv: []string{"chat", "kill", "devbox:probe", "--exit"},
		},
		{
			name:   "kill of a chat named with this machine's own name stays here, the prefix cut",
			answer: dispatched{stdout: "killed BLOG\n"},
			run: func(s *Service) (any, error) {
				_, out, err := s.chatKill(context.Background(), nil, KillInput{Target: "mac:BLOG"})
				return out, err
			},
			want:     ActionOutput{Status: "ok", Message: "killed BLOG"},
			wantArgv: []string{"chat", "kill", "BLOG"},
		},
		{
			name:   "a link with no chat is the CLI's refusal",
			answer: dispatched{code: 2, stderr: "pfm chat status: devbox:: no chat after the link name\n"},
			run: func(s *Service) (any, error) {
				_, out, err := s.chatStatus(context.Background(), nil, StatusInput{Target: "devbox:"})
				return out, err
			},
			want:      StatusOutput{},
			wantError: true,
			wantArgv:  []string{"chat", "status", "--json", "devbox:"},
		},
	}
	for _, row := range rows {
		service, argvs := linkedService(row.answer)
		got, err := row.run(service)
		if err != nil != row.wantError || !reflect.DeepEqual(got, row.want) ||
			!reflect.DeepEqual(*argvs, [][]string{row.wantArgv}) {
			t.Errorf("%s = %+v, err %v, argv %q; want %+v, argv %q", row.name, got, err, *argvs, row.want, row.wantArgv)
		}
	}
}

func TestChatLSNamesTheMachineOfEveryRow(t *testing.T) {
	t.Parallel()
	local := []compose.Row{
		{
			Kind:        compose.LiveClaude,
			ID:          "root-chat",
			Name:        "r",
			Socket:      "cc-r",
			SessionName: "r",
			PaneID:      "%2",
			CWD:         "/work/acme",
		},
	}
	remote := func(_ context.Context, all bool, _ string) ([]link.Chat, []error) {
		if !all {
			t.Errorf("remote listing asked all=false, want all: the caller's repository is unknown")
		}
		return []link.Chat{
				{Machine: "devbox", Name: "builder", Session: "cc-b", State: "idle", Dir: "~/acme"},
				{Machine: "devbox", Name: "probe", Session: "cc-p", State: "busy", Dir: "~/zeta"},
			},
			[]error{errors.New("pi: unreachable (connection refused)")}
	}
	service := newService("test", &backend{
		chat: &selectingChatVerbs{rows: local}, paths: paths.Values{TmuxDir: t.TempDir()},
		selfName: "mac", remoteChats: remote,
		links: config.LinkConfig{Links: map[string]config.Link{"devbox": {Host: "devbox"}}},
	})
	every := [][3]string{{"mac", "r", "unknown"}, {"devbox", "builder", "idle"}, {"devbox", "probe", "busy"}}
	rows := []struct {
		name      string
		input     LSInput
		want      [][3]string
		matched   int
		truncated bool
	}{
		{"every repo", LSInput{All: true}, every, 3, false},
		{"an unscoped caller", LSInput{}, every, 3, false},
		{"a project filter", LSInput{All: true, Project: "ZETA"}, [][3]string{{"devbox", "probe", "busy"}}, 1, false},
		{"a limit", LSInput{All: true, Limit: 2}, every[:2], 3, true},
	}
	wantErrors := []string{"pi: unreachable (connection refused)"}
	for _, row := range rows {
		_, output, err := service.chatLS(context.Background(), nil, row.input)
		if err != nil {
			t.Fatalf("%s: ls: %v", row.name, err)
		}
		var got [][3]string
		for _, listed := range output.Rows {
			got = append(got, [3]string{listed.Machine, listed.Name, listed.State})
		}
		if !reflect.DeepEqual(got, row.want) || output.Count != len(row.want) || output.Matched != row.matched ||
			output.Truncated != row.truncated || !reflect.DeepEqual(output.Errors, wantErrors) {
			t.Errorf("%s: ls rows (machine, name, state) = %v, count %d, matched %d, truncated %v, errors %v; "+
				"want %v, %d, %d, %v, %v", row.name, got, output.Count, output.Matched, output.Truncated,
				output.Errors, row.want, len(row.want), row.matched, row.truncated, wantErrors)
		}
	}
}
