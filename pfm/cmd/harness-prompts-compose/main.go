// Package main is harness-prompts-compose, the fence gate's fleet-prompt
// composer: for every engine that carries one (paths.CarriesFleetPrompt) it composes the fleet prompt from a
// clone's harness-prompt tree through the installer's door
// (installer.HarnessPrompt), writes it under an output root at the path
// install writes it in a clone (paths.GeneratedHarnessPromptIn) and prints one
// "composed {path}" line. infra/fence/checks.sh compares the output with the
// tracked pfm/harness-prompts/generated.
//
//	harness-prompts-compose <clone> <out-root>
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const usage = "usage: harness-prompts-compose <clone> <out-root>"

func main() {
	os.Exit(composeAll(os.Args[1:], os.Stdout, os.Stderr))
}

// composeAll composes every engine's prompt into root; exit 2 on a usage error, 1 on
// the first engine that cannot be composed or written, its error named.
func composeAll(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 || args[0] == "" || args[1] == "" {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	clone, root := args[0], args[1]
	for _, id := range pfmengine.All() {
		if !paths.CarriesFleetPrompt(id) {
			continue
		}
		content, err := installer.HarnessPrompt(clone, id)
		if err != nil {
			fmt.Fprintf(stderr, "harness-prompts-compose: compose %s: %v\n", id, err)
			return 1
		}
		target := paths.GeneratedHarnessPromptIn(root, id)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			fmt.Fprintf(stderr, "harness-prompts-compose: create %s: %v\n", filepath.Dir(target), err)
			return 1
		}
		if err := atomicfile.Write(target, content, 0o644); err != nil {
			fmt.Fprintf(stderr, "harness-prompts-compose: write %s: %v\n", target, err)
			return 1
		}
		fmt.Fprintf(stdout, "composed %s\n", target)
	}
	return 0
}
