package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// splitPackages is the packages whose traced binary runs as several processes, `{package}={parts}` words. Each
// is hundreds of short serial tests that one process ran last and alone at the proof's end.
// UNIT_PROOF_SHARDS replaces the table.
const splitPackages = "internal/installer=6 internal/hookentry=4 internal/doctor=4 internal/chat=4"

var splitWord = regexp.MustCompile(`^([^=]+)=([1-9]\d*)$`)

// partsOf is the parts pkg's binary runs as, 1 when table does not name it. Every word is checked, not only
// pkg's: a misspelt word would otherwise split nothing, silently.
func partsOf(table, pkg string) (int, error) {
	parts := 1
	for _, word := range strings.Fields(table) {
		fields := splitWord.FindStringSubmatch(word)
		if fields == nil {
			return 0, fmt.Errorf("UNIT_PROOF_SHARDS: %s is no {package}={parts}", word)
		}
		if fields[1] == pkg {
			count, err := strconv.Atoi(fields[2])
			if err != nil {
				return 0, fmt.Errorf("UNIT_PROOF_SHARDS: %s: %w", word, err)
			}
			parts = count
		}
	}
	return parts, nil
}

// wrapped is one test binary go test handed to its -exec wrapper.
type wrapped struct {
	out, pkg, slug, pkgdir string
	argv                   []string // the binary and its arguments
	env                    []string
	stdout, stderr         *os.File
	jail                   []string // the jail tests the binary holds beside its unit tests
}

// runTestBinary runs argv in the hostile ambient, on Linux traced, and answers its exit status.
func runTestBinary(out string, argv []string) int {
	cwd, err := syscall.Getwd() // the kernel's own answer: $PWD may spell a link
	if err != nil {
		return blind("read the package directory:", err)
	}
	w := &wrapped{
		out: out, argv: argv, pkgdir: cwd, env: ambientEnv(out, paths.OSEnv{}), stdout: os.Stdout, stderr: os.Stderr,
	}
	z, err := readZones(out)
	if err != nil {
		w.slug = "zones"
		return w.fail("", err)
	}
	w.pkg = strings.TrimPrefix(strings.TrimPrefix(cwd, filepath.Join(z.checkout, "pfm")), "/")
	if w.pkg == "" {
		w.pkg = "."
	}
	w.slug = strings.ReplaceAll(w.pkg, "/", "%")
	if w.jail, err = readJailTests(out, cwd); err != nil {
		return w.fail("", err)
	}
	syscall.Umask(ambientUmask)
	table, replaced := paths.OSEnv{}.Lookup("UNIT_PROOF_SHARDS")
	if !replaced {
		table = splitPackages
	}
	parts, err := partsOf(table, w.pkg)
	if err != nil {
		return w.fail("", err)
	}
	if parts > 1 && tracesCalls {
		return w.runParts(parts)
	}
	return w.runPart("", argv, w.stdout, w.stderr)
}

// fail records one error the verdict reports, keyed by the part it befell, and answers exitBlind.
func (w *wrapped) fail(part string, err error) int {
	name := w.slug
	if part != "" {
		name += "#" + part
	}
	file := filepath.Join(w.out, "errors", name)
	text := strings.ReplaceAll(err.Error(), "\n", " ")
	fmt.Fprintln(w.stderr, "UNIT-PROOF ERROR", text)
	if err := errors.Join(
		os.MkdirAll(filepath.Dir(file), 0o755), keepPartError(file, text),
	); err != nil {
		fmt.Fprintln(w.stderr, "UNIT-PROOF ERROR", file, "not written:", err)
	}
	return exitBlind
}

// keepPartError adds line to file: a part's later error never replaces the first.
func keepPartError(file, line string) error {
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line + "\n")
	return errors.Join(err, f.Close())
}

// runPart runs one process of the binary, traced where the platform can, its rows under the part's own file.
// A process that ended well but could not be judged fails: its verdict must not read as a pass. The binary's jail
// tests are another run's (the gate step pfm.unit).
func (w *wrapped) runPart(part string, argv []string, stdout, stderr *os.File) int {
	if len(w.jail) > 0 {
		argv = slices.Insert(slices.Clone(argv), 1, "-test.skip=^("+strings.Join(w.jail, "|")+")$")
	}
	status, err := w.process(part, argv, stdout, stderr)
	if err == nil {
		return status
	}
	where := w.pkg
	if part != "" {
		where += " (part " + part + ")"
	}
	unjudged := w.fail(part, fmt.Errorf("%s: %w", where, err))
	if status != 0 {
		return status
	}
	return unjudged
}

var (
	listedTest  = regexp.MustCompile(`^(?:Test|Fuzz|Example)[^\s/]*$`)
	startedTest = regexp.MustCompile(`(?m)^.?=== RUN {3}([^\s/]*)$`) // test2json's framing puts one marker byte first
)

// runParts deals the binary's tests over parts processes that run at once, each on its own -test.run list;
// their output follows in part order. The names come from a traced -test.list run, and a listed test no part
// started is an error.
func (w *wrapped) runParts(parts int) int {
	outputs := filepath.Join(w.out, "parts", w.slug)
	if err := os.MkdirAll(outputs, 0o755); err != nil {
		return w.fail("names", fmt.Errorf("%s: %w", w.pkg, err))
	}
	defer func() {
		if err := os.RemoveAll(outputs); err != nil {
			fmt.Fprintln(w.stderr, "unitproof: drop the parts' output:", err)
		}
	}()
	binary := w.argv[0]
	listed, status, err := w.captured(outputs, "list", []string{binary, "-test.list=."})
	if err != nil || status != 0 {
		// Keyed `names`, not `list`: the list run's own error, if any, stays beside it.
		return w.fail("names", fmt.Errorf("%s: its test list could not be read: %s", w.pkg, finalLine(listed, err)))
	}
	var names []string
	for line := range strings.Lines(string(listed)) {
		if name := strings.TrimSuffix(line, "\n"); listedTest.MatchString(name) && !slices.Contains(w.jail, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return w.fail("names", fmt.Errorf("%s: its binary lists no unit test to split", w.pkg))
	}
	slices.Sort(names)
	names = slices.Compact(names)
	runs := make([][]string, min(parts, len(names)))
	for i, name := range names {
		runs[i%len(runs)] = append(runs[i%len(runs)], name)
	}
	type ended struct {
		output []byte
		status int
		err    error
	}
	done := make([]chan ended, len(runs))
	for i, run := range runs {
		done[i] = make(chan ended, 1)
		go func() {
			argv := append(slices.Clone(w.argv), "-test.run=^("+strings.Join(run, "|")+")$")
			output, status, err := w.captured(outputs, strconv.Itoa(i+1), argv)
			done[i] <- ended{output, status, err}
		}()
	}
	exit, started := 0, map[string]bool{}
	for i := range runs {
		part := <-done[i]
		_, writeErr := w.stdout.Write(part.output)
		if err := errors.Join(part.err, writeErr); err != nil {
			exit = w.fail(strconv.Itoa(i+1), fmt.Errorf("%s: %w", w.pkg, err))
		}
		for _, match := range startedTest.FindAllSubmatch(part.output, -1) {
			started[string(match[1])] = true
		}
		if exit == 0 {
			exit = part.status
		}
	}
	lost := slices.DeleteFunc(names, func(name string) bool { return started[name] })
	// A part that failed already fails the package; the tests behind its failure are no second error.
	if exit == 0 && len(lost) > 0 {
		return w.fail("lost", fmt.Errorf("%s: %d listed test(s) ran in no part, first %s", w.pkg, len(lost), lost[0]))
	}
	return exit
}

// captured is runPart with its output, both streams as one, read back from a file: a descendant that outlives
// the binary holds a file open without holding anybody up.
func (w *wrapped) captured(dir, part string, argv []string) (output []byte, status int, err error) {
	file, err := os.Create(filepath.Join(dir, part))
	if err != nil {
		return nil, exitBlind, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	status = w.runPart(part, argv, file, file)
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, status, err
	}
	output, err = io.ReadAll(file)
	return output, status, err
}

func finalLine(output []byte, err error) string {
	if err != nil {
		return err.Error()
	}
	lines := bytes.Split(bytes.TrimSpace(output), []byte("\n"))
	return string(lines[len(lines)-1])
}
