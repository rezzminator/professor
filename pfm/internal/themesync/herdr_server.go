package themesync

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// herdrClientSettle is how long a swapped config text stays after its server's reload.
const herdrClientSettle = 150 * time.Millisecond

// herdrReloadServers asks every running Herdr server to reread its config, each by
// its own socket. A server rereads the config path it started with and a
// reload names no file (probed on Herdr 0.9.5: neither
// sessions/{name}/config.toml nor the client's HERDR_CONFIG_PATH reaches a
// running server), so a named session with a theme of its own (own, its
// config text by session) is reloaded while the path holds its text, and the
// path then gets the shared text back. A default server that is not up is the
// "applies when Herdr starts" case; a named one (an ended session's socket)
// is passed over; anything else an error, the other servers still reloaded.
// The servers sharing the file reload after the swap-back, each swap held
// herdrClientSettle past its reload.
// shortcut: a server that starts or reloads during the swap reads that
// session's theme; upgrade when Herdr reloads a named config file.
func (s *session) herdrReloadServers(ctx context.Context, binary string, own map[string]string) (string, error) {
	path, err := s.herdrPath()
	if err != nil {
		return "", err
	}
	servers, err := herdrServers(s.env.Home)
	if err != nil {
		return "", err
	}
	var shared []byte
	if len(own) > 0 {
		if shared, err = os.ReadFile(path); err != nil {
			return "", fmt.Errorf("themesync: read %s: %w", path, err)
		}
	}
	// Each session of its own first, then the servers sharing the file once
	// it holds the shared text again: a client rereads a moment after its
	// server's reload returns (probed on Herdr 0.9.5: a default client
	// reloaded just before a swap showed the swapped text 3 times in 20), so
	// a shared server reloaded before a swap can show another session's theme.
	slices.SortStableFunc(servers, func(a, b herdrServer) int {
		_, ownA := own[a.session]
		_, ownB := own[b.session]
		return cmp.Compare(boolRank(ownB), boolRank(ownA))
	})
	var notes []string
	var errs []error
	swapped := false
	if len(own) > 0 {
		s.state.HerdrSessions = maps.Clone(s.state.HerdrSessions)
	}
	for _, server := range servers {
		content, picked := own[server.session]
		if swapped && !picked {
			errs = append(errs, s.replaceFile(path, shared))
			swapped = false
		}
		stamp, client := "", ""
		if picked {
			if stamp, err = herdrSocketStamp(server.socket); err != nil {
				errs = append(errs, err)
				continue
			}
			attached := false
			log := filepath.Join(filepath.Dir(server.socket), herdrClientLog)
			if client, attached, err = herdrClientStart(log); err != nil {
				errs = append(errs, err)
				continue
			}
			if !attached {
				// A client still connecting may miss this reload: left
				// uncredited, read-back keeps it DRIFT until a reload after its
				// handshake.
				client = ""
			}
			if err := s.replaceFile(path, []byte(content)); err != nil {
				errs = append(errs, err)
				continue
			}
			swapped = true
		}
		note, err := s.herdrReloadServer(ctx, binary, path, server)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if note != "" {
			notes = append(notes, note)
		}
		if picked {
			// A client rereads a moment after the reload returns (1 in 25
			// missed a swap-back at once, 0 in 25 after 50 ms, Herdr 0.9.5).
			if err := clockOr(wallClock).Sleep(ctx, herdrClientSettle); err != nil {
				errs = append(errs, err)
			}
		}
		if pick, found := s.state.HerdrSessions[server.session]; picked && found {
			pick.Served, pick.Client = stamp, client
			s.state.HerdrSessions[server.session] = pick
		}
	}
	if swapped {
		errs = append(errs, s.replaceFile(path, shared))
	}
	return strings.Join(notes, "; "), errors.Join(errs...)
}

// herdrServer is one Herdr server's socket and the named session it serves ("" for the default).
type herdrServer struct{ socket, session string }

// herdrDefaultSocket is the default session's server socket, whose directory holds every session's.
func herdrDefaultSocket(home string) (string, error) {
	return paths.HerdrServerSocket(&paths.MapEnv{
		Values: map[string]string{"XDG_CONFIG_HOME": paths.OSEnv{}.Get("XDG_CONFIG_HOME")}, HomeDir: home,
	})
}

// herdrServers are the sockets of every Herdr server that may be up: the
// default session's and each named session's (sessions/{name}/herdr.sock
// under the same directory).
func herdrServers(home string) ([]herdrServer, error) {
	socket, err := herdrDefaultSocket(home)
	if err != nil {
		return nil, err
	}
	servers := []herdrServer{{socket: socket}}
	named, err := filepath.Glob(filepath.Join(filepath.Dir(socket), herdrSessionsDir, "*", "herdr.sock"))
	if err != nil {
		return nil, fmt.Errorf("themesync: list the Herdr sessions: %w", err)
	}
	for _, path := range named {
		servers = append(servers, herdrServer{socket: path, session: filepath.Base(filepath.Dir(path))})
	}
	return servers, nil
}

// herdrSocketStamp is a server socket's identity, its modification time,
// set when a server binds it: "" while no socket is there.
func herdrSocketStamp(socket string) (string, error) {
	info, err := os.Stat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("themesync: stat the Herdr socket %s: %w", socket, err)
	}
	return strconv.FormatInt(info.ModTime().UnixNano(), 10), nil
}

// herdrSessionsRestarted names each session with a theme of its own whose
// server socket or client start line is not the one its theme was last
// reloaded through: a server or client started since then shows the shared
// theme (a client paints the config file it reads at its own start).
func (s *session) herdrSessionsRestarted() ([]string, error) {
	if len(s.state.HerdrSessions) == 0 {
		return nil, nil
	}
	servers, err := herdrServers(s.env.Home)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, server := range servers {
		pick, own := s.state.HerdrSessions[server.session]
		if server.session == "" || !own {
			continue
		}
		stamp, err := herdrSocketStamp(server.socket)
		if err != nil {
			return nil, err
		}
		client, _, err := herdrClientStart(filepath.Join(filepath.Dir(server.socket), herdrClientLog))
		if err != nil {
			return nil, err
		}
		if stamp != pick.Served || client != pick.Client {
			names = append(names, server.session)
		}
	}
	return names, nil
}

func boolRank(value bool) int {
	if value {
		return 1
	}
	return 0
}

// herdrReloadServer is one server's reload: HERDR_SOCKET_PATH names it, and
// an inherited HERDR_SESSION cannot steer the client elsewhere.
func (s *session) herdrReloadServer(ctx context.Context, binary, path string, server herdrServer) (string, error) {
	var environment []string
	for _, entry := range deps.EnvironmentWith("HERDR_CONFIG_PATH", path) {
		if !strings.HasPrefix(entry, "HERDR_SESSION=") && !strings.HasPrefix(entry, herdr.EnvSocket+"=") {
			environment = append(environment, entry)
		}
	}
	environment = append(environment, herdr.EnvSocket+"="+server.socket)
	label := "themesync: herdr server reload-config"
	if server.session != "" {
		label += " (session " + server.session + ")"
	}
	result, err := s.env.Runner.Run(ctx, []string{binary, "server", "reload-config"}, deps.RunOptions{Env: environment})
	if err != nil {
		return "", fmt.Errorf("%s: %w", label, err)
	}
	if result.ExitCode == 0 {
		note, err := herdrReloadAcknowledgement(result.Stdout, result.Stderr)
		if server.session != "" && note != "" {
			note = "session " + server.session + ": " + note
		}
		return note, err
	}
	text := strings.TrimSpace(string(result.Stderr) + " " + string(result.Stdout))
	switch {
	case !herdr.ServerNotRunning(text):
		return "", fmt.Errorf("%s exited %d: %s", label, result.ExitCode, text)
	case server.session != "":
		return "", nil
	}
	return herdrDeferred, nil
}
