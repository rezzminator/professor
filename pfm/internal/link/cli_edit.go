package link

import (
	"fmt"
	"io"
	"maps"

	"github.com/rezzminator/professor/pfm/internal/config"
)

func runRename(args []string, stderr io.Writer, d Deps) int {
	if len(args) != 2 {
		return usage(stderr)
	}
	old, name := args[0], args[1]
	link, ok := d.Config.Links[old]
	if !ok {
		return unknownLink(stderr, "rename", old)
	}
	if err := config.ValidateLinkName(name); err != nil {
		return refuse(stderr, "rename", err)
	}
	if _, exists := d.Config.Links[name]; exists {
		fmt.Fprintf(stderr, "pfm link rename: a link named %s exists\n", name)
		return 1
	}
	links := maps.Clone(d.Config.Links)
	delete(links, old)
	links[name] = link
	return recordLinks(stderr, "rename", d.Config, d.Config.Self, links)
}

func runRm(args []string, stderr io.Writer, d Deps) int {
	if len(args) != 1 {
		return usage(stderr)
	}
	if _, ok := d.Config.Links[args[0]]; !ok {
		return unknownLink(stderr, "rm", args[0])
	}
	links := maps.Clone(d.Config.Links)
	delete(links, args[0])
	return recordLinks(stderr, "rm", d.Config, d.Config.Self, links)
}

// runSelf sets this machine's self name, or prints the name its rows show.
func runSelf(args []string, stdout, stderr io.Writer, d Deps) int {
	switch len(args) {
	case 0:
		name, err := SelfName(d.Config.LinkConfig, d.Env)
		if err != nil {
			fmt.Fprintf(stderr, "pfm link self: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, name)
		return 0
	case 1:
		if err := config.ValidateLinkName(args[0]); err != nil {
			return refuse(stderr, "self", err)
		}
		return recordLinks(stderr, "self", d.Config, args[0], d.Config.Links)
	}
	return usage(stderr)
}

func recordLinks(stderr io.Writer, verb string, cfg config.Config, self string, links map[string]config.Link) int {
	if err := config.WriteLinks(cfg, self, links); err != nil {
		fmt.Fprintf(stderr, "pfm link %s: %v\n", verb, err)
		return 1
	}
	return 0
}
