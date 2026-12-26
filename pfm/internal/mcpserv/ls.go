package mcpserv

// The public ls: crosschat's chats as this tool's rows, filtered and bounded by the tool's payload contract.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gitroot"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// allRepos is the scope of a listing no repo narrows.
const allRepos = "all repos"

// lsChats answers ls for repo, a repository root, or "" for every repository: the running chats, with all
// the ended and the killed ones too, or with killed those alone.
func (current *backend) lsChats(ctx context.Context, input LSInput, repo string) (LSOutput, error) {
	if current.chat == nil {
		return LSOutput{}, fmt.Errorf("ls verb is not configured")
	}
	if input.All && input.Killed {
		return LSOutput{}, fmt.Errorf("all and killed are mutually exclusive")
	}
	limit := input.Limit
	if limit == 0 {
		limit = defaultChatLSLimit
	}
	if limit < 0 || limit > maxChatLSLimit {
		return LSOutput{}, fmt.Errorf("limit must be between 1 and %d", maxChatLSLimit)
	}
	listed, err := current.chat.Chats(ctx, chatrouter.ChatsRequest{Repo: repo, Killed: input.Killed, Ended: input.All})
	if err != nil {
		return LSOutput{}, err
	}
	if input.All {
		killed, err := current.chat.Chats(ctx, chatrouter.ChatsRequest{Repo: repo, Killed: true})
		if err != nil {
			return LSOutput{}, err
		}
		listed.Rows = append(listed.Rows, killed.Rows...)
		listed.Warnings = append(listed.Warnings, killed.Warnings...)
	}
	output := LSOutput{
		Errors: listed.Warnings, Rows: []ChatRow{}, KilledCount: listed.KilledCount,
		Filter: input.Project, Scope: allRepos, Elsewhere: listed.Elsewhere,
	}
	if repo != "" {
		output.Scope = repo
	}
	for index := range listed.Rows {
		row := &listed.Rows[index]
		project := filepath.Base(gitroot.RepoRoot(row.Directory))
		if !chat.MatchesProject(input.Project, project, row.Directory) {
			continue
		}
		output.Matched++
		if len(output.Rows) >= limit {
			continue
		}
		output.Rows = append(output.Rows, current.chatRow(row, project))
	}
	output.Count, output.Truncated = len(output.Rows), output.Matched > len(output.Rows)
	return output, nil
}

func (current *backend) chatRow(row *chatrouter.Listed, project string) ChatRow {
	out := ChatRow{
		Session: row.Session, ID: row.SessionID, Engine: row.Engine, State: row.State, Dir: row.Directory,
		Project: project, Name: row.Name, Kind: chatRowKind(row), Killed: row.Killed,
		Pane: row.Seat.Pane, Herdr: row.Presence, LostNote: row.LostNote,
	}
	if row.State == headless.StateDead {
		out.State = chat.StateResumable
	}
	if out.ID == "" {
		out.ID = row.ChatID
	}
	if out.Session == "" {
		out.Session = out.ID
	}
	switch row.Seat.Backend {
	case spawn.BackendHerdr:
		out.Backend, out.Socket = spawn.BackendHerdr, row.Seat.SocketPath
		if workspace, _, found := strings.Cut(row.Seat.Pane, ":"); found {
			out.HerdrWorkspace = workspace
		}
	default:
		if row.Seat.SocketPath != "" {
			out.Socket = filepath.Base(row.Seat.SocketPath)
		}
	}
	homes := pfmconfig.Config{Accounts: current.accounts, CodexAccounts: current.codexAccounts}
	switch row.Engine {
	case pfmengine.Claude:
		out.Account = homes.AccountOwningConfigDir(row.Home)
	case pfmengine.Codex:
		out.Account = homes.CodexAccountOwningHome(row.Home)
	}
	return out
}

func chatRowKind(row *chatrouter.Listed) string {
	live, resume := compose.LiveClaude, compose.ResumeClaude
	switch row.Engine {
	case pfmengine.Codex:
		live, resume = compose.LiveCodex, compose.ResumeCodex
	case pfmengine.OpenCode:
		live, resume = compose.LiveOpenCode, compose.ResumeOpenCode
	}
	if row.State == headless.StateDead {
		return resume.String()
	}
	return live.String()
}
