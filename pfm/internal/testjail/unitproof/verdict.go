package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	modulePath  = "github.com/rezzminator/professor/pfm"
	wholeBinary = "(package)" // stands for the test of a package that failed with no failing test
)

// reachedRow is one row of reach.tsv.
type reachedRow struct {
	pkg, kind, target string
	count             int
	sample            string
}

// verdict is what the run's tests and reach rows add up to.
type verdict struct {
	out         string
	traced      bool
	errors      []string // why the proof could not look
	events      int
	outputs     map[testKey][]string
	status      map[testKey]string // top-level tests, pass, fail or skip
	packages    map[string]string
	causes      []causeRow
	counts      map[string]int
	missingTool int
	reach       []*reachedRow
}

// readVerdict reads out's events, errors, reach rows and tripwires and writes its reach.tsv and causes.tsv.
func readVerdict(out string, traced bool) (*verdict, error) {
	v := &verdict{
		out: out, traced: traced, outputs: map[testKey][]string{}, status: map[testKey]string{},
		packages: map[string]string{}, counts: map[string]int{},
	}
	for _, step := range []func() error{v.readErrors, v.readEvents, v.writeCauses, v.readReach, v.writeReach} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func (v *verdict) readErrors() error {
	entries, err := os.ReadDir(filepath.Join(v.out, "errors"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read the wrappers' errors: %w", err)
	}
	for _, entry := range entries {
		body, err := os.ReadFile(filepath.Join(v.out, "errors", entry.Name()))
		if err != nil {
			return fmt.Errorf("read the wrappers' errors: %w", err)
		}
		v.errors = append(v.errors, strings.TrimSpace(string(body)))
	}
	return nil
}

func (v *verdict) readReach() error {
	dir := filepath.Join(v.out, "reach")
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist) && v.traced:
		v.errors = append(v.errors, fmt.Sprintf("no traced binary: %s holds no judged one", dir))
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("read the reach rows: %w", err)
	}
	merged := map[[3]string]*reachedRow{}
	for _, entry := range entries {
		body, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return fmt.Errorf("read the reach rows: %w", err)
		}
		// a split binary leaves one file a part ({slug}#{part}.tsv): its package's rows are one set
		slug, _, _ := strings.Cut(strings.TrimSuffix(entry.Name(), ".tsv"), "#")
		pkg := strings.ReplaceAll(slug, "%", "/")
		for line := range strings.Lines(string(body)) {
			cells := strings.SplitN(strings.TrimSuffix(line, "\n"), "\t", 4)
			if len(cells) != 4 {
				return fmt.Errorf("a reach row of %s has %d cells: %s", entry.Name(), len(cells), line)
			}
			count, err := strconv.Atoi(cells[2])
			if err != nil {
				return fmt.Errorf("a reach row of %s: %w", entry.Name(), err)
			}
			key := [3]string{pkg, cells[0], cells[1]}
			if merged[key] == nil {
				merged[key] = &reachedRow{pkg: pkg, kind: cells[0], target: cells[1], sample: cells[3]}
				v.reach = append(v.reach, merged[key])
			}
			merged[key].count += count
		}
	}
	return v.readTripwires()
}

func (v *verdict) readTripwires() error {
	body, err := os.ReadFile(tripwireLog(v.out))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read the tripwires: %w", err)
	}
	trips := map[string]int{}
	for line := range strings.Lines(string(body)) {
		trips[oneCell.Replace(strings.TrimSuffix(line, "\n"))]++
	}
	for _, target := range slices.Sorted(maps.Keys(trips)) {
		v.reach = append(v.reach, &reachedRow{"-", "tripwire", target, trips[target], target})
	}
	return nil
}

func (v *verdict) writeReach() error {
	var body strings.Builder
	for _, row := range v.reach {
		fmt.Fprintf(&body, "%s\t%s\t%s\t%d\t%s\n", row.pkg, row.kind, row.target, row.count, row.sample)
	}
	if err := os.WriteFile(filepath.Join(v.out, "reach.tsv"), []byte(body.String()), 0o644); err != nil {
		return fmt.Errorf("write the reach rows: %w", err)
	}
	return nil
}

// exit is 0 for a pass, 1 for a failing test, a reach row or a skip naming a missing tool, and exitBlind when
// the proof could not look.
func (v *verdict) exit() int {
	switch {
	case len(v.errors) > 0:
		return exitBlind
	case v.counts[failed] > 0 || len(v.reach) > 0 || v.missingTool > 0:
		return 1
	default:
		return 0
	}
}

// report is the run's printed answer, its last line the verdict.
func (v *verdict) report() string {
	var text strings.Builder
	word := [...]string{"PASS", "FAIL", "ERROR"}[v.exit()]
	switch word {
	case "FAIL":
		v.reportFailure(&text)
	case "ERROR":
		fmt.Fprintf(&text, "UNIT-PROOF ERROR %s\n", v.errors[0])
	}
	kinds := map[string]int{}
	for _, row := range v.reach {
		kinds[row.kind]++
	}
	syscalls := "traced"
	if !v.traced {
		syscalls = "not traced (" + platform + ")"
	}
	fmt.Fprintf(&text, "UNIT-PROOF %s · tests %d pass %d fail %d skip · reach %d rows (%d exec · %d read · %d write · "+
		"%d socket · %d tripwire) · syscalls %s · %s\n", word, v.counts[passed], v.counts[failed], v.counts[skipped],
		len(v.reach), kinds["exec"], kinds["read"], kinds["write"], kinds["socket"], kinds["tripwire"], syscalls, v.out)
	return text.String()
}

// reportFailure prints the first reach rows, then each failing test by package and name with its first output
// lines, so a log whose out directory is gone (a CI runner's) still names them.
func (v *verdict) reportFailure(text *strings.Builder) {
	const rows, tests, lines = 40, 60, 3
	for _, row := range v.reach[:min(rows, len(v.reach))] {
		fmt.Fprintf(text, "%s %s ×%d (%s)\n", row.kind, row.target, row.count, row.pkg)
	}
	if more := len(v.reach) - rows; more > 0 {
		fmt.Fprintf(text, "… %d more reach rows in %s/reach.tsv\n", more, v.out)
	}
	failing := v.failing()
	for _, key := range failing[:min(tests, len(failing))] {
		fmt.Fprintf(text, "--- FAIL %s %s\n", key.pkg, key.test)
		body := told(v.outputs[key])
		for _, line := range body[:min(lines, len(body))] {
			fmt.Fprintf(text, "    %s\n", firstRunes(line, 300))
		}
	}
	if more := len(failing) - tests; more > 0 {
		fmt.Fprintf(text, "… %d more failing tests in %s/causes.tsv\n", more, v.out)
	}
}
