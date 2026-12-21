package link

import (
	"context"
	"sort"

	"github.com/rezzminator/professor/pfm/internal/config"
)

// Origin is the chat on another machine a message comes from: that machine's self name and the
// sender's label and session id there. It travels as optional flags between `--protocol N` and the
// verb, so protocol 1 holds and a call with no origin is byte-identical to before.
type Origin struct {
	Machine, Label, ID string
}

const (
	flagFromMachine = "--from-machine"
	flagFromLabel   = "--from-label"
	flagFromID      = "--from-sid"
)

func (o Origin) flags() []string {
	if o.Machine == "" {
		return nil
	}
	flags := []string{flagFromMachine, o.Machine}
	if o.Label != "" {
		flags = append(flags, flagFromLabel, o.Label)
	}
	if o.ID != "" {
		flags = append(flags, flagFromID, o.ID)
	}
	return flags
}

// parseOrigin reads the leading origin flags of an answer's arguments and returns the rest; ok is
// false for a flag with no value or an origin with no machine.
func parseOrigin(args []string) (origin Origin, rest []string, ok bool) {
	rest = args
	for len(rest) > 0 {
		var target *string
		switch rest[0] {
		case flagFromMachine:
			target = &origin.Machine
		case flagFromLabel:
			target = &origin.Label
		case flagFromID:
			target = &origin.ID
		}
		if target == nil {
			break
		}
		if len(rest) < 2 {
			return origin, rest, false
		}
		*target, rest = rest[1], rest[2:]
	}
	return origin, rest, origin.Machine != "" || (origin.Label == "" && origin.ID == "")
}

type originKey struct{}

// WithOrigin carries an answer's origin to the chat verb it runs.
func WithOrigin(ctx context.Context, origin Origin) context.Context {
	return context.WithValue(ctx, originKey{}, origin)
}

// OriginFrom is the origin WithOrigin stored.
func OriginFrom(ctx context.Context) (Origin, bool) {
	origin, ok := ctx.Value(originKey{}).(Origin)
	return origin, ok && origin.Machine != ""
}

// BackLink is this machine's link name for the machine that calls itself machine: the first link, by
// name, whose recorded remote self name matches. "" means no link leads back there.
func BackLink(cfg config.LinkConfig, machine string) string {
	names := make([]string, 0, len(cfg.Links))
	for name, remote := range cfg.Links {
		if remote.Self == machine {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}
