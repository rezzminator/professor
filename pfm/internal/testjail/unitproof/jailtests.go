package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func jailTestsFile(out string) string { return filepath.Join(out, "jail-tests.tsv") }

// writeJailTests writes down for the wrappers the jail tests of the run's packages, scripts/jailtests' own rows;
// none where the binaries hold none. A listing that fails is an error: read as no jail test, it would run them.
func (p *proof) writeJailTests(ctx context.Context) error {
	var rows []byte
	if p.tagged {
		list := append([]string{"go", "list", "-e", "-tags", "jail", "-f", "{{.Dir}}"}, p.packages...)
		listed, err := p.answer(ctx, list)
		if err != nil {
			return fmt.Errorf("the packages' directories: %w", err)
		}
		argv := []string{"go", "run", "./scripts/jailtests"}
		for line := range strings.Lines(string(listed)) {
			if dir := strings.TrimSuffix(line, "\n"); dir != "" { // empty: a pattern that names no package
				argv = append(argv, dir)
			}
		}
		if len(argv) > 3 {
			if rows, err = p.answer(ctx, argv); err != nil {
				return fmt.Errorf("the jail tests could not be listed: %w", err)
			}
		}
	}
	if err := os.WriteFile(jailTestsFile(p.out), rows, 0o644); err != nil {
		return fmt.Errorf("keep the jail tests' names: %w", err)
	}
	return nil
}

// readJailTests is the jail tests writeJailTests wrote down for the package directory dir.
func readJailTests(out, dir string) ([]string, error) {
	body, err := os.ReadFile(jailTestsFile(out))
	if err != nil {
		return nil, fmt.Errorf("read the jail tests' names: %w", err)
	}
	var names []string
	for line := range strings.Lines(string(body)) {
		if name, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), dir+"\t"); ok {
			names = append(names, name)
		}
	}
	return names, nil
}
