package link

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"maps"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Usage is `pfm link`'s usage, one line per verb.
var Usage = []string{
	"usage: pfm link add [name] {ssh-host}   link another machine's pfm (asks the name on a terminal)",
	"       pfm link ls                      every link, answered live",
	"       pfm link rename {old} {new}",
	"       pfm link test [name]             probe again and record pfm's path, self name, protocol, version",
	"       pfm link rm {name}",
	"       pfm link self [name]             this machine's name on its own rows; bare: print it",
}

// ProbeTimeout bounds one link's probe.
const ProbeTimeout = 30 * time.Second

// Deps is what `pfm link` reads and runs.
type Deps struct {
	Config   config.Config
	Client   *Client
	Env      paths.Env
	Clock    clock.Clock
	Terminal bool
	Stdin    io.Reader
	reader   *bufio.Reader
}

// Main runs `pfm link {args…}`: 0 done, 1 a link failed, 2 usage, 4 no such link.
func Main(ctx context.Context, args []string, stdout, stderr io.Writer, d Deps) int {
	if len(args) == 0 {
		return usage(stderr)
	}
	d.reader = bufio.NewReader(d.Stdin)
	verb, rest := args[0], args[1:]
	switch verb {
	case "add":
		return runAdd(ctx, rest, stdout, stderr, d)
	case "ls":
		return runLs(ctx, rest, stdout, stderr, d)
	case "test":
		return runTest(ctx, rest, stdout, stderr, d)
	case "rename":
		return runRename(rest, stderr, d)
	case "rm":
		return runRm(rest, stderr, d)
	case "self":
		return runSelf(rest, stdout, stderr, d)
	}
	return usage(stderr)
}

func usage(stderr io.Writer) int {
	fmt.Fprintln(stderr, strings.Join(Usage, "\n"))
	return 2
}

func refuse(stderr io.Writer, verb string, err error) int {
	fmt.Fprintf(stderr, "pfm link %s: %v\n", verb, err)
	return 2
}

func (d *Deps) ask(stdout io.Writer, prompt string) (string, error) {
	fmt.Fprint(stdout, prompt)
	line, err := d.reader.ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("read answer: %w", err)
	}
	return strings.TrimSpace(line), nil
}

func runAdd(ctx context.Context, args []string, stdout, stderr io.Writer, d Deps) int {
	name, host := "", ""
	switch len(args) {
	case 1:
		host = args[0]
	case 2:
		name, host = args[0], args[1]
	default:
		return usage(stderr)
	}
	if name == "" {
		if !d.Terminal {
			return usage(stderr)
		}
		answer, err := d.ask(stdout, "name for this link: ")
		if err != nil {
			return refuse(stderr, "add", err)
		}
		name = answer
	}
	if err := config.ValidateLinkName(name); err != nil {
		return refuse(stderr, "add", err)
	}
	if err := config.ValidateLinkHost(host); err != nil {
		return refuse(stderr, "add", err)
	}
	if _, exists := d.Config.Links[name]; exists {
		fmt.Fprintf(stderr, "pfm link add: a link named %s exists (pfm link rm %s first)\n", name, name)
		return 1
	}
	probeCtx, cancel := clock.WithTimeout(ctx, d.Clock, ProbeTimeout)
	defer cancel()
	found, err := d.Client.Probe(probeCtx, name, host)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	self := d.Config.Self
	if self == "" && d.Terminal {
		if self, err = d.askSelf(stdout); err != nil {
			return refuse(stderr, "add", err)
		}
	}
	links := maps.Clone(d.Config.Links)
	if links == nil {
		links = map[string]config.Link{}
	}
	links[name] = found
	if err := config.WriteLinks(d.Config, self, links); err != nil {
		fmt.Fprintf(stderr, "pfm link add: %v\n", err)
		return 1
	}
	printRows(stdout, []Named{{Name: name, Link: found}})
	return 0
}

// askSelf asks the self name at the first link; an empty answer keeps the host name.
func (d *Deps) askSelf(stdout io.Writer) (string, error) {
	host, err := SelfName(config.LinkConfig{}, d.Env)
	if err != nil {
		return "", err
	}
	answer, err := d.ask(stdout, "name for this machine (empty keeps "+host+"): ")
	if err != nil || answer == "" {
		return "", err
	}
	return answer, config.ValidateLinkName(answer)
}

func unknownLink(stderr io.Writer, verb, name string) int {
	fmt.Fprintf(stderr, "pfm link %s: %v\n", verb, &UnknownLinkError{Name: name})
	return 4
}
