// Package main is jailtests: it lists the jail tests of the package directories it is given, so one
// jail-tagged test binary runs twice, its unit half with these names skipped (-test.skip, under
// PFM_TEST_TIER=unit, internal/testjail/tier.go) and its jail half with these names alone (-test.run).
// It reads the source with go/parser and compiles no package:
//
//	go run ./scripts/jailtests DIR...
//
// Each row is `{DIR}\t{name}`, DIR as given, a directory's names sorted: every top-level Test, Fuzz and
// Example function a `{name}_jail_test.go` or `{name}_jail_{os}_test.go` file declares, of the files
// `go test -tags jail` builds on this GOOS. A directory without one has no row; a caller must not hand
// its empty list to -test.run, which then runs every test.
// BROKEN STATE: a directory or file that cannot be read or parsed, or a name a unit test file of the
// directory declares too, prints `jailtests: {why}` on stderr, no row, and exits 2.
package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// jailName is a jail file's name; pfm/scripts/arch-check.sh C34 holds each to the jail build tag.
var jailName = regexp.MustCompile(`_jail(_(linux|darwin))?_test\.go$`)

func main() { os.Exit(listJailTests(os.Args[1:], os.Stdout, os.Stderr)) }

// listJailTests prints the rows of every directory, or one error and no row.
func listJailTests(dirs []string, stdout, stderr io.Writer) int {
	rows, err := jailTestRows(dirs)
	if err == nil {
		_, err = io.WriteString(stdout, rows)
	}
	if err != nil {
		fmt.Fprintf(stderr, "jailtests: %v\n", err)
		return 2
	}
	return 0
}

func jailTestRows(dirs []string) (string, error) {
	if len(dirs) == 0 {
		return "", errors.New("no directory named (usage: jailtests DIR...)")
	}
	var rows strings.Builder
	for _, dir := range dirs {
		names, err := jailTests(dir)
		if err != nil {
			return "", err
		}
		for _, name := range names {
			fmt.Fprintf(&rows, "%s\t%s\n", dir, name)
		}
	}
	return rows.String(), nil
}

// jailTests is the sorted jail test names of the one package directory dir.
func jailTests(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	tagged := build.Default
	tagged.BuildTags = append(slices.Clone(tagged.BuildTags), "jail")
	jail, unit := map[string]string{}, map[string]string{} // test name to its file
	for _, entry := range entries {
		file := entry.Name()
		if !strings.HasSuffix(file, "_test.go") {
			continue
		}
		// Parsed before it is matched: an unreadable or empty file is then an error, never a file this
		// platform leaves out.
		tests, err := testFuncs(filepath.Join(dir, file))
		if err != nil {
			return nil, err
		}
		built, err := tagged.MatchFile(dir, file)
		if err != nil {
			return nil, fmt.Errorf("read the build constraint of %s: %w", filepath.Join(dir, file), err)
		}
		if !built {
			continue
		}
		into := unit
		if jailName.MatchString(file) {
			into = jail
		}
		for _, name := range tests {
			into[name] = file
		}
	}
	names := make([]string, 0, len(jail))
	for name := range jail {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if file, twice := unit[name]; twice {
			return nil, fmt.Errorf(
				"%s: %s is declared in %s and in %s: no -run or -skip by name can tell them apart",
				dir, name, jail[name], file,
			)
		}
	}
	return names, nil
}

// testFuncs is every top-level Test, Fuzz and Example function of the Go file at path, by go test's own
// naming rule: what follows the prefix opens with no lower-case letter.
func testFuncs(path string) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, decl := range file.Decls {
		function, ok := decl.(*ast.FuncDecl)
		if !ok || function.Recv != nil || function.Name.Name == "TestMain" {
			continue
		}
		for _, prefix := range []string{"Test", "Fuzz", "Example"} {
			rest, ok := strings.CutPrefix(function.Name.Name, prefix)
			if first, _ := utf8.DecodeRuneInString(rest); ok && (rest == "" || !unicode.IsLower(first)) {
				names = append(names, function.Name.Name)
			}
		}
	}
	return names, nil
}
