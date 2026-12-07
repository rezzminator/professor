package spawn

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// shareWithAccount lets the other of an engine account pair into the chat server just born, so a
// pfm run as the account (its hooks, MCP server, statusline) and the launching user's reach the
// same servers: tmux's server-access names it (tmux 3.3 and later refuse every other uid; the
// socket's group is already the pair's, its setgid directory gives it). The launching user's
// birth also opens Herdr's socket to the account's group (engineaccount.ShareSocket): Herdr checks
// no peer, only the socket's mode. A refused grant is a warning and the chat still opens: the
// engine runs, only its pfm calls back into tmux or Herdr fail.
func (tmux TmuxSpawner) shareWithAccount(ctx context.Context, socket string) {
	grantee, err := engineaccount.TmuxGrantee()
	if err == nil && grantee != "" {
		output, runErr := tmux.command(ctx, socket, "server-access", "-a", grantee).CombinedOutput()
		if runErr != nil && strings.TrimSpace(string(output)) != "user "+grantee+" is already added" {
			err = errors.Join(runErr, errors.New(strings.TrimSpace(string(output))))
		}
	}
	if err != nil {
		obs.Logger(ctx).Warn("engine account: chat server not shared", "socket", socket, "grantee", grantee, "err", err)
	}
	if !engineaccount.Wraps() {
		return
	}
	env := tmux.Env
	if env == nil {
		env = paths.OSEnv{}
	}
	herdr, err := paths.HerdrServerSocket(env)
	if err == nil {
		if _, statErr := os.Lstat(herdr); errors.Is(statErr, os.ErrNotExist) {
			return // no Herdr server serves here: nothing to share
		}
		err = engineaccount.ShareSocket(herdr)
	}
	if err != nil {
		obs.Logger(ctx).Warn("engine account: Herdr socket not shared", "socket", herdr, "err", err)
	}
}
