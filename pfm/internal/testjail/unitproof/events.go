package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// How a test or a package ended, go test's words.
const (
	passed  = "pass"
	failed  = "fail"
	skipped = "skip"
)

type testKey struct{ pkg, test string }

func compareTests(a, b testKey) int {
	return cmp.Or(cmp.Compare(a.pkg, b.pkg), cmp.Compare(a.test, b.test))
}

func shortPackage(pkg string) string {
	if pkg == modulePath {
		return "."
	}
	return strings.TrimPrefix(pkg, modulePath+"/")
}

func (v *verdict) readEvents() error {
	file, err := os.Open(filepath.Join(v.out, "tests.json"))
	if err != nil {
		return fmt.Errorf("no test event: %w", err)
	}
	defer func() { _ = file.Close() }() // only read
	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			v.event(line)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read the test events: %w", err)
		}
	}
	if v.events == 0 {
		v.errors = append(v.errors, fmt.Sprintf("no test event in %s/tests.json", v.out))
	}
	return nil
}

func (v *verdict) event(line []byte) {
	var event struct{ Package, Test, Action, Output string }
	if json.Unmarshal(line, &event) != nil {
		return // go build's own lines share the stream; with no event left the proof is an ERROR
	}
	pkg := shortPackage(event.Package)
	ended := event.Action == passed || event.Action == failed || event.Action == skipped
	if event.Test == "" {
		key := testKey{pkg, wholeBinary}
		if event.Action == "output" {
			v.outputs[key] = append(v.outputs[key], event.Output)
		} else if ended {
			v.packages[pkg] = event.Action
		}
		return
	}
	v.events++
	top, _, sub := strings.Cut(event.Test, "/")
	key := testKey{pkg, top}
	if event.Action == "output" {
		v.outputs[key] = append(v.outputs[key], event.Output)
	} else if ended && !sub {
		v.status[key] = event.Action
	}
}

// failing is the failing tests in order, then each package that failed with no failing test.
func (v *verdict) failing() []testKey {
	var found []testKey
	named := map[string]bool{}
	for _, key := range slices.SortedFunc(maps.Keys(v.status), compareTests) {
		if v.status[key] == failed {
			found = append(found, key)
			named[key.pkg] = true
		}
	}
	for _, pkg := range slices.Sorted(maps.Keys(v.packages)) {
		if v.packages[pkg] == failed && !named[pkg] {
			found = append(found, testKey{pkg, wholeBinary})
		}
	}
	return found
}
