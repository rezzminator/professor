package call

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// HerdrBridge is a pfm tmux chat client proved in a Herdr pane's foreground.
type HerdrBridge struct {
	TmuxSocket, Session string
	ClientPID           int
}

type bridgeProver struct {
	values     paths.Values
	proc       gather.ProcFS
	foreground func(ctx context.Context, socket, pane string) ([]int, error)
	tmux       func(ctx context.Context, socketPath string, args ...string) (string, error)
}

// bridgeForeground reads one pane's foreground pids through pane.process_info
// and refuses a reply that does not name that very pane.
func bridgeForeground(
	call func(ctx context.Context, socket string, lines ...[]byte) ([]json.RawMessage, error),
	seq func() uint64,
) func(ctx context.Context, socket, pane string) ([]int, error) {
	return func(ctx context.Context, socket, pane string) ([]int, error) {
		line, err := herdr.ProcessInfo{Pane: pane, Seq: seq()}.Line()
		if err != nil {
			return nil, fmt.Errorf("render pane.process_info of %s: %w", pane, err)
		}
		results, err := call(ctx, socket, line)
		if err != nil {
			return nil, fmt.Errorf("pane.process_info of %s: %w", pane, err)
		}
		if len(results) != 1 {
			return nil, fmt.Errorf("pane.process_info of %s answered %d results, want 1", pane, len(results))
		}
		processes, err := herdr.ParsePaneProcesses(results[0])
		if err != nil {
			return nil, fmt.Errorf("decode pane.process_info of %s: %w", pane, err)
		}
		if processes.Pane != pane {
			return nil, fmt.Errorf("pane.process_info of %s answered for pane %q", pane, processes.Pane)
		}
		pids, err := processes.PIDs()
		if err != nil {
			return nil, fmt.Errorf("decode pane.process_info of %s: %w", pane, err)
		}
		return pids, nil
	}
}

var bridgeTmuxWaitDelay = time.Second // past it, Wait closes a killed client's pipes its stopped server holds

// bridgeTmux runs one tmux read within gather.ProbeTimeout, bound by gather.ProbeContext as gather.TmuxRead
// is: a stopped or wedged pfm server is this proof's named failure, never a painter stalled on it.
func bridgeTmux(ctx context.Context, socketPath string, args ...string) (string, error) {
	readCtx, cancel := gather.ProbeContext(ctx, socketPath)
	defer cancel()
	var stderr strings.Builder
	command := pfmtmux.Exec(readCtx, "", socketPath, args...)
	command.Stderr = &stderr
	command.WaitDelay = bridgeTmuxWaitDelay
	output, err := command.Output()
	if err != nil && ctx.Err() == nil && errors.Is(readCtx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("tmux %s on %s: %w within %s",
			strings.Join(args, " "), socketPath, gather.ErrServerUnresponsive, gather.ProbeTimeout)
	}
	if err != nil {
		return "", fmt.Errorf("tmux %s on %s: %w: %s", strings.Join(args, " "), socketPath, err,
			strings.TrimSpace(stderr.String()))
	}
	return string(output), nil
}

var (
	errNotTmuxClient     = errors.New("not a tmux client")
	errForeignTmuxServer = errors.New("outside pfm's tmux directory")
	errNoHerdrBridge     = errors.New("no pfm tmux client in its foreground")
	// errBridgeClientExited: a foreground pid or its tmux server exited mid-proof, so it hosts no bridge client now.
	errBridgeClientExited = errors.New("exited during the proof")
)

// prove returns the first foreground pid proved a pfm bridge client; every
// refusal is joined into the error, so an unproved pane names each reason.
func (prover bridgeProver) prove(ctx context.Context, socket, pane string) (HerdrBridge, error) {
	pids, err := prover.foreground(ctx, socket, pane)
	if err != nil {
		return HerdrBridge{}, fmt.Errorf("herdr pane %s bridge ownership unproved: %w", pane, err)
	}
	if len(pids) == 0 {
		return HerdrBridge{}, fmt.Errorf("herdr pane %s bridge ownership unproved: %w", pane, errNoHerdrBridge)
	}
	var refusals []error
	noBridge := true
	for _, pid := range pids {
		bridge, err := prover.client(ctx, pid)
		if err == nil {
			return bridge, nil
		}
		noBridge = noBridge && (errors.Is(err, errNotTmuxClient) || errors.Is(err, errForeignTmuxServer) ||
			errors.Is(err, errBridgeClientExited))
		refusals = append(refusals, fmt.Errorf("herdr pane %s bridge client %d ownership unproved: %w", pane, pid, err))
	}
	if noBridge {
		refusals = append(refusals, errNoHerdrBridge)
	}
	return HerdrBridge{}, errors.Join(refusals...)
}

// client proves one foreground pid is a pfm tmux client attached to a session
// that carries pfm's Herdr record.
func (prover bridgeProver) client(ctx context.Context, pid int) (HerdrBridge, error) {
	first, err := prover.proc.Stat(pid)
	if err != nil {
		return HerdrBridge{}, clientReadError("read start identity", err)
	}
	argv, err := prover.proc.Cmdline(pid)
	if err != nil {
		return HerdrBridge{}, clientReadError("read command line", err)
	}
	socketPath, err := prover.serverSocket(argv)
	if err != nil {
		return HerdrBridge{}, err
	}
	clientFormat := "#{client_pid}" + pfmtmux.Separator + "#{session_name}"
	output, err := prover.tmux(ctx, socketPath, "list-clients", "-F", clientFormat)
	if err != nil && gather.ServerGoneText(err.Error()) { // its server ended mid-proof, so the client did too
		return HerdrBridge{}, fmt.Errorf("list clients of %s: %w: %w", socketPath, errBridgeClientExited, err)
	}
	if err != nil {
		return HerdrBridge{}, fmt.Errorf("list clients of %s: %w", socketPath, err)
	}
	session := ""
	for line := range strings.SplitSeq(output, "\n") {
		fields := pfmtmux.FormatSplit(strings.TrimRight(line, "\r"), 2)
		if len(fields) == 2 && fields[0] == strconv.Itoa(pid) {
			session = fields[1]
			break
		}
	}
	if session == "" {
		return HerdrBridge{}, fmt.Errorf("not attached to tmux server %s", socketPath)
	}
	// "=name:" is tmux's exact-session target: a bare "=name" reads as no
	// session at all, and a bare "name" may match another session by prefix.
	// No -q: a failed read carries tmux's reason, never an empty record; tmux
	// refuses an unset user option as "invalid option: @name", the one
	// refusal that means the session holds no record.
	raw, err := prover.tmux(ctx, socketPath, "show-options", "-v", "-t", "="+session+":", herdr.StoredOption)
	if err != nil && strings.Contains(err.Error(), "invalid option: "+herdr.StoredOption) {
		raw, err = "", nil
	}
	if err != nil {
		return HerdrBridge{}, fmt.Errorf("read %s of session %s: %w", herdr.StoredOption, session, err)
	}
	if strings.TrimSpace(raw) == "" {
		return HerdrBridge{}, fmt.Errorf(
			"session %s on %s holds no pfm Herdr record: re-attach the chat in its Herdr tab to record it",
			session,
			socketPath,
		)
	}
	var stored herdr.Stored
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &stored); err != nil {
		return HerdrBridge{}, fmt.Errorf("decode %s of session %s: %w", herdr.StoredOption, session, err)
	}
	// A record whose only content is an empty client map is as empty as {}.
	if len(stored.Clients) == 0 {
		stored.Clients = nil
	}
	if reflect.ValueOf(stored).IsZero() {
		return HerdrBridge{}, fmt.Errorf("session %s on %s holds an empty pfm Herdr record %q", session, socketPath,
			strings.TrimSpace(raw))
	}
	second, err := prover.proc.Stat(pid)
	if err != nil {
		return HerdrBridge{}, clientReadError("reread start identity", err)
	}
	if second.StartTime != first.StartTime {
		return HerdrBridge{}, fmt.Errorf("start identity changed during the proof (%d then %d)",
			first.StartTime, second.StartTime)
	}
	return HerdrBridge{TmuxSocket: socketPath, Session: session, ClientPID: pid}, nil
}

// clientReadError names a failed proc read of a foreground pid: one gather.IsGone
// calls exited is errBridgeClientExited, every other failure stays unproved.
func clientReadError(read string, err error) error {
	if gather.IsGone(err) {
		return fmt.Errorf("%s: %w: %w", read, errBridgeClientExited, err)
	}
	return fmt.Errorf("%s: %w", read, err)
}

// serverSocket reads the tmux server a client command line names: -S wins over
// -L as in tmux, and only a server inside pfm's tmux directory is a pfm server.
func (prover bridgeProver) serverSocket(argv []string) (string, error) {
	if len(argv) == 0 { // a zombie's, or a process's that exited since the list
		return "", fmt.Errorf("%w: empty command line %q", errNotTmuxClient, argv)
	}
	if argv[0] == "" {
		return "", fmt.Errorf("not a tmux client: empty command line %q", argv)
	}
	label, socketPath, isTmux := pfmtmux.NamedServer(argv)
	if !isTmux {
		return "", fmt.Errorf("%w: %q", errNotTmuxClient, argv)
	}
	if socketPath != "" {
		clean := filepath.Clean(socketPath)
		if filepath.Dir(clean) != filepath.Clean(prover.values.TmuxDir) {
			return "", fmt.Errorf("tmux server %s %w %s", socketPath, errForeignTmuxServer, prover.values.TmuxDir)
		}
		return clean, nil
	}
	if label == "" {
		return "", fmt.Errorf("tmux client names no pfm tmux server: %q", argv)
	}
	resolved, err := prover.values.SocketUnder(label)
	if err != nil {
		return "", fmt.Errorf("tmux client names no pfm tmux server: %w", err)
	}
	return resolved, nil
}
