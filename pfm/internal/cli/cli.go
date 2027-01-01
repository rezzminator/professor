// Package cli holds the flag-set and exit-code conventions every pfm command
// shares: usage on stderr, --help exits 0, flags before or after positionals,
// and a close that records the first failure as exit 1.
package cli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

// Help collects a command's usage and the flag declarations that produced it.
// A dispatcher can ask the real parser for --help, then distinguish a request
// for help from a literal option value without parsing the user's arguments
// (which may run callbacks) or keeping a second list of options.
type Help struct {
	bytes.Buffer
	Flags *flag.FlagSet
}

func NewFlagSet(name, usage string, stderr io.Writer) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	if help, ok := stderr.(*Help); ok {
		help.Flags = flags
	}
	flags.Usage = func() {
		fmt.Fprintln(stderr, usage)
		if _, ok := stderr.(*Help); ok {
			flags.PrintDefaults()
		}
	}
	return flags
}

func ParseFlags(flags *flag.FlagSet, args []string) (int, bool) {
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, false
		}
		return 2, false
	}
	return 0, true
}

// IsHelpFlag accepts both help names with either Go flag prefix.
func IsHelpFlag(word string) bool {
	return word == "--help" || word == "-h" || word == "-help" || word == "--h"
}

// ExpandHeadlessFileArgs turns the lab's file lists into repeatable flags.
// Scalar values are opaque. Only an unconsumed -- starts the native engine arguments.
func ExpandHeadlessFileArgs(flags *flag.FlagSet, args []string) ([]string, []string, bool) {
	var expanded []string
	framed := false
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--" {
			return expanded, args[index+1:], framed
		}
		name, _, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if strings.HasPrefix(arg, "-") && (name == "files" || name == "labels") {
			framed = true
			if inline {
				expanded = append(expanded, arg)
			} else {
				for index+1 < len(args) && !strings.HasPrefix(args[index+1], "-") {
					index++
					expanded = append(expanded, "--"+name+"="+args[index])
				}
			}
			continue
		}
		expanded = append(expanded, arg)
		if index+1 < len(args) && TakesValue(flags, arg) {
			index++
			expanded = append(expanded, args[index])
		}
	}
	return expanded, nil, framed
}

// FlagBoundary locates the first unconsumed --. A value (including "--")
// belongs to its option, even when it looks like a delimiter.
func FlagBoundary(flags *flag.FlagSet, args []string) int {
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			return i
		}
		if TakesValue(flags, args[i]) {
			i++
		}
	}
	return len(args)
}

// TakesValue reports whether arg consumes the next word, without running a flag's setter.
func TakesValue(flags *flag.FlagSet, arg string) bool {
	if flags == nil || !strings.HasPrefix(arg, "-") || strings.Contains(arg, "=") {
		return false
	}
	option := flags.Lookup(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"))
	if option == nil {
		return false
	}
	boolean, ok := option.Value.(interface{ IsBoolFlag() bool })
	return !ok || !boolean.IsBoolFlag()
}

// Terminated reports whether Parse consumed a delimiter, not a flag value.
func Terminated(flags *flag.FlagSet, args []string) bool {
	consumed := len(args) - flags.NArg()
	return consumed > 0 && args[consumed-1] == "--" && FlagBoundary(flags, args[:consumed]) < consumed
}

// ParseFlagsAnywhere accepts flags before or after positional arguments.
func ParseFlagsAnywhere(flags *flag.FlagSet, args []string) ([]string, int, bool) {
	positional := make([]string, 0, 2)
	for {
		if code, ok := ParseFlags(flags, args); !ok {
			return nil, code, false
		}
		rest := flags.Args()
		if len(rest) == 0 {
			return positional, 0, true
		}
		if Terminated(flags, args) {
			return append(positional, rest...), 0, true
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// ParseFlagsAroundName reads flags on both sides of one positional name:
// `pfm chat new seat --engine cx` keeps --engine. When *name is already set by
// its flag, every positional is returned as it stands. Otherwise the first
// positional becomes *name, flags after it are read, and the rest starts at the
// first word that is not a flag; `--` ends flag parsing, so a word that looks
// like a flag (`explain the -h output`) stays positional instead of printing
// usage or arming a flag.
func ParseFlagsAroundName(flags *flag.FlagSet, name *string, args []string) ([]string, int, bool) {
	if code, ok := ParseFlags(flags, args); !ok {
		return nil, code, false
	}
	positional := flags.Args()
	if *name != "" || len(positional) == 0 {
		return positional, 0, true
	}
	*name = positional[0]
	if Terminated(flags, args) {
		return positional[1:], 0, true
	}
	if code, ok := ParseFlags(flags, positional[1:]); !ok {
		return nil, code, false
	}
	return flags.Args(), 0, true
}

func CloseResource(closer io.Closer, label string, stderr io.Writer, exitCode *int) {
	if err := closer.Close(); err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", label, err)
		if *exitCode == 0 {
			*exitCode = 1
		}
	}
}

// StringList collects a repeated flag in command-line order.
type StringList []string

func (list *StringList) String() string {
	return fmt.Sprintf("%v", []string(*list))
}

func (list *StringList) Set(value string) error {
	if value == "" {
		return fmt.Errorf("a then steer must be non-empty")
	}
	*list = append(*list, value)
	return nil
}

var _ flag.Value = (*StringList)(nil)

// WriteLines renders CLI usage with one newline per line, including blank lines.
func WriteLines(writer io.Writer, lines []string) {
	for _, line := range lines {
		fmt.Fprintln(writer, line)
	}
}
