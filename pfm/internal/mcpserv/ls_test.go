package mcpserv

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gitroot"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testjail/fakegit"
)

// selectingChatVerbs lists fixture rows: chat.List answers the caller's identity through chat.Select, and
// Chats scopes them by repository as the real verb does.
type selectingChatVerbs struct {
	fakeChatVerbs
	rows []compose.Row
}

// herdrOf is the fixture presence of a row: derived from its id so a test can
// tell that every listed row carries its own.
func herdrOf(row compose.Row) string { return "pane-of-" + row.ID }

func (verbs *selectingChatVerbs) List(_ context.Context, request chat.ListRequest) (chat.ListResult, error) {
	return chat.Select(verbs.rows, 0, request), nil
}

func (verbs *selectingChatVerbs) Chats(_ context.Context, request chatrouter.ChatsRequest) (chatrouter.Chats, error) {
	var listed chatrouter.Chats
	if request.Killed {
		return listed, nil // the fixtures hold no killed row
	}
	for index := range verbs.rows {
		row := &verbs.rows[index]
		if request.Repo != "" && gitroot.RepoRoot(row.CWD) != request.Repo {
			listed.Elsewhere++
			continue
		}
		listed.Rows = append(listed.Rows, chatrouter.Listed{
			State: "unknown", SessionID: row.ID, Name: row.Name, Directory: row.CWD, Session: row.SessionName,
			Engine: compose.EngineForKind(row.Kind), Presence: herdrOf(*row),
		})
	}
	return listed, nil
}

// ls scopes to the caller's repository when _meta.threadId resolves the
// caller, and says it listed every repository when it does not.
func TestChatLSScopesToTheResolvedCallersRepository(t *testing.T) {
	t.Parallel()
	fixture := testjail.GitRepoWithWorktrees(t, &fakegit.Runner{}, "acme")
	rows := []compose.Row{
		{
			Kind:        compose.LiveCodex,
			ID:          "thread-a",
			Name:        "a",
			Socket:      "cx-a",
			SessionName: "a",
			PaneID:      "%1",
			CWD:         fixture.Inner,
		},
		{
			Kind:        compose.LiveClaude,
			ID:          "root-chat",
			Name:        "r",
			Socket:      "cc-r",
			SessionName: "r",
			PaneID:      "%2",
			CWD:         fixture.Repo,
		},
		{
			Kind:        compose.LiveCodex,
			ID:          "thread-b",
			Name:        "b",
			Socket:      "cx-b",
			SessionName: "b",
			PaneID:      "%3",
			CWD:         fixture.Other,
		},
	}
	service := newService("test", &backend{
		chat: &selectingChatVerbs{rows: rows}, paths: paths.Values{TmuxDir: t.TempDir()},
	})
	ids := func(output LSOutput) []string {
		listed := make([]string, 0, len(output.Rows))
		for _, row := range output.Rows {
			listed = append(listed, row.ID)
		}
		return listed
	}

	caller := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Meta: mcp.Meta{"threadId": "thread-a"}}}
	_, scoped, err := service.chatLS(context.Background(), caller, LSInput{})
	if err != nil {
		t.Fatalf("ls with a resolved callEngine: %v", err)
	}
	if got, want := ids(scoped), []string{"thread-a", "root-chat"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ls from a worktree caller listed %v, want the repo's chats %v", got, want)
	}
	for _, row := range scoped.Rows {
		if want := "pane-of-" + row.ID; row.Herdr != want {
			t.Fatalf("scoped row %s herdr = %q, want %q (its own, after the scope filter)", row.ID, row.Herdr, want)
		}
	}
	if scoped.Scope != fixture.Repo || scoped.Elsewhere != 1 {
		t.Fatalf("scoped ls scope=%q elsewhere=%d, want %q and 1", scoped.Scope, scoped.Elsewhere, fixture.Repo)
	}

	_, everywhere, err := service.chatLS(context.Background(), nil, LSInput{})
	if err != nil {
		t.Fatalf("ls without a callEngine: %v", err)
	}
	if got := ids(everywhere); len(got) != 3 {
		t.Fatalf("ls without a caller listed %v, want every repository", got)
	}
	if everywhere.Scope != "all repos — caller cwd unknown" || everywhere.Elsewhere != 0 {
		t.Fatalf(
			"unresolved ls scope=%q elsewhere=%d, want the unknown-caller line",
			everywhere.Scope,
			everywhere.Elsewhere,
		)
	}

	_, all, err := service.chatLS(context.Background(), caller, LSInput{All: true})
	if err != nil || len(all.Rows) != 3 || all.Scope != "all repos" {
		t.Fatalf(
			"ls all from a resolved caller = %d rows scope %q err %v, want every repository",
			len(all.Rows),
			all.Scope,
			err,
		)
	}
}

// A row's account is the one that owns its engine home, however the home is spelled.
func TestChatRowNamesTheAccountThroughALinkedHome(t *testing.T) {
	root := t.TempDir()
	home, linked := filepath.Join(root, "home"), filepath.Join(root, "linked")
	if err := errors.Join(os.Mkdir(home, 0o700), os.Symlink(home, linked)); err != nil {
		t.Fatal(err)
	}
	current := &backend{accounts: []pfmconfig.Account{{ID: 2, ConfigDir: home}}}
	row := current.chatRow(&chatrouter.Listed{Engine: pfmengine.Claude, Home: linked}, "p")
	if row.Account != 2 {
		t.Fatalf("account = %d, want 2", row.Account)
	}
	current.codexAccounts = []pfmconfig.CodexAccount{{ID: 3, Home: home}}
	if row = current.chatRow(&chatrouter.Listed{Engine: pfmengine.Codex, Home: home}, "p"); row.Account != 3 {
		t.Fatalf("codex account = %d, want 3", row.Account)
	}
}
