package link

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Client runs remote verbs. Runner is the exec seam: tests hand it a deps.FakeRunner standing in
// for ssh, so no test ever reaches a real host.
type Client struct {
	Runner     deps.Runner
	ControlDir func() (string, error)
}

// ConnectTimeout is ssh's ConnectTimeout, in seconds.
const ConnectTimeout = 10

// controlPersist keeps a link's master connection this many seconds after its last call, so a
// listing's next call skips the handshake.
const controlPersist = 60

// serverAliveInterval is ssh's ServerAliveInterval, in seconds: a remote update's build can print
// nothing for minutes, and an idle connection must not be dropped by a NAT or firewall meanwhile.
const serverAliveInterval = 30

// outputLimit bounds what one remote answer may hold in memory.
const outputLimit = 16 << 20

// NewClient is the production Client: ssh through runner (nil: the real one) and the pfm-owned
// control-socket directory.
func NewClient(runner deps.Runner) *Client {
	if runner == nil {
		runner = obs.Runner(deps.RealRunner{})
	}
	return &Client{Runner: runner, ControlDir: func() (string, error) { return paths.TempDir("link") }}
}

// Call runs `{pfm} internal link --protocol N {verb} args…` on link and returns its Response; a
// failure of any kind, the remote's own refusal included, is an *Error.
func (c *Client) Call(
	ctx context.Context,
	name string,
	link config.Link,
	verb string,
	args ...string,
) (Response, error) {
	return c.invoke(ctx, name, link, Origin{}, verb, args...)
}

func (c *Client) invoke(
	ctx context.Context,
	name string,
	link config.Link,
	origin Origin,
	verb string,
	args ...string,
) (Response, error) {
	words := []string{link.PFM, "internal", "link", "--protocol", strconv.Itoa(Protocol)}
	words = append(words, origin.flags()...)
	words = append(words, verb)
	result, err := c.ssh(ctx, name, link.Host, remotePFM(append(words, args...)))
	if err != nil {
		return Response{}, err
	}
	return decodeResponse(name, result)
}

// ChatFrom is Chat for a message another machine's chat sends: origin names the sender, so the
// answering pfm signs the delivery with it instead of deriving a sender from its own ssh session.
func (c *Client) ChatFrom(
	ctx context.Context,
	name string,
	link config.Link,
	origin Origin,
	args ...string,
) (Response, error) {
	return c.invoke(ctx, name, link, origin, VerbChat, args...)
}

// AttachLine is the shell line that opens `pfm chat {args…}` on link in this terminal: the same ssh
// transport options as every remote call, with a tty, for the K1 eval protocol's one line.
func (c *Client) AttachLine(link config.Link, args ...string) (string, error) {
	dir, err := c.ControlDir()
	if err != nil {
		return "", fmt.Errorf("control socket directory: %w", err)
	}
	argv := sshArgv(dir, link.Host, true, remotePFM(append([]string{link.PFM, "chat"}, args...)))
	return remoteCommand(argv), nil
}

// remotePFM is the shell line that runs pfm's words on a linked machine. A non-interactive ssh command
// runs on sshd's bare PATH, which on macOS holds neither Homebrew's tmux nor ~/.local/bin's claude, so
// the line puts paths.ServicePath first, its $HOME expanded by the remote POSIX shell.
func remotePFM(words []string) string {
	return `PATH="` + paths.ServicePath("$HOME") + `:$PATH" ` + remoteCommand(words)
}

// remoteCommand is words as one shell line, each word quoted.
func remoteCommand(words []string) string {
	quoted := make([]string, len(words))
	for index, word := range words {
		quoted[index] = cmdparse.Quote(word)
	}
	return strings.Join(quoted, " ")
}

// Chat runs `pfm chat {args…}` on link; Response carries its exit status and both streams.
func (c *Client) Chat(ctx context.Context, name string, link config.Link, args ...string) (Response, error) {
	return c.Call(ctx, name, link, VerbChat, args...)
}

// ssh is the one exec every remote call takes: the user's own ssh config, never a prompt, a
// bounded connect and one shared master connection per host. A failure ssh itself reports is
// classified here; the remote command's own exit is the caller's to read.
func (c *Client) ssh(ctx context.Context, name, host, command string) (deps.RunResult, error) {
	dir, err := c.ControlDir()
	if err != nil {
		return deps.RunResult{}, &Error{
			Link:   name,
			Kind:   KindFailed,
			Detail: "control socket directory: " + err.Error(),
		}
	}
	result, err := c.Runner.Run(ctx, sshArgv(dir, host, false, command), deps.RunOptions{OutputLimit: outputLimit})
	switch {
	case ctx.Err() != nil:
		return result, &Error{Link: name, Kind: KindTimeout, Detail: "no answer before the deadline"}
	case err != nil:
		return result, &Error{Link: name, Kind: KindFailed, Detail: "run ssh: " + err.Error()}
	case result.ExitCode == sshExit && !looksLikeJSON(result.Stdout):
		return result, classifySSH(name, string(result.Stderr))
	}
	return result, nil
}

// sshArgv is the one ssh command line every remote exec and attach takes; tty asks for a terminal.
func sshArgv(dir, host string, tty bool, command string) []string {
	argv := []string{"ssh"}
	if tty {
		argv = append(argv, "-t")
	}
	return append(argv,
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout="+strconv.Itoa(ConnectTimeout),
		"-o", "ServerAliveInterval="+strconv.Itoa(serverAliveInterval),
		"-o", "ControlMaster=auto",
		"-o", "ControlPersist="+strconv.Itoa(controlPersist),
		"-o", "ControlPath="+controlPath(dir, host),
		"--", host, command,
	)
}

// controlPath names a host's master socket by a short hash instead of ssh's %C: a socket path
// must fit macOS's 104-byte sun_path with ssh's 17-character temporary suffix, and the per-user
// temp directory alone can take half of it.
func controlPath(dir, host string) string {
	sum := sha256.Sum256([]byte(host))
	return filepath.Join(dir, hex.EncodeToString(sum[:])[:8])
}

func looksLikeJSON(stdout []byte) bool {
	return strings.HasPrefix(lastOutputLine(string(stdout)), "{")
}

// decodeResponse reads a remote answer from the last line of stdout, past anything a remote shell's rc
// file printed first. Output that is no Response means the remote pfm has no link verb (an old pfm's
// usage refusal, exit 2, or its unknown-subcommand refusal naming "link") or failed before answering.
func decodeResponse(name string, result deps.RunResult) (Response, error) {
	var response Response
	if err := json.Unmarshal([]byte(lastOutputLine(string(result.Stdout))), &response); err != nil {
		if result.ExitCode == 2 || strings.Contains(string(result.Stderr), `unknown subcommand "link"`) {
			return Response{}, &Error{Link: name, Kind: KindProtocol}
		}
		detail := lastOutputLine(string(result.Stderr))
		if detail == "" {
			detail = fmt.Sprintf("remote pfm exited %d with no link answer", result.ExitCode)
		}
		return Response{}, &Error{Link: name, Kind: KindFailed, Detail: detail}
	}
	if response.Protocol != Protocol {
		return response, &Error{Link: name, Kind: KindProtocol, Remote: response.Protocol}
	}
	if response.Error != "" {
		return response, &Error{Link: name, Kind: KindFailed, Detail: response.Error}
	}
	return response, nil
}
