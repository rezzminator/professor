//go:build e2e

package e2e

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// previousBuild is the previous-release pfm a background goroutine clones,
// checks out and builds while the test goroutine runs the earlier phases.
type previousBuild struct {
	done chan struct{}
	path string
	err  error
}

// startPreviousBuild starts cloning the previous release and building its pfm
// in the background. The test goroutine makes the temporary directories and
// reads the tag first; the goroutine calls no t method, and a cleanup waits
// for it before those directories are removed.
func (h *e2eHarness) startPreviousBuild() {
	h.t.Helper()
	clone := filepath.Join(h.t.TempDir(), "previous")
	output := filepath.Join(h.t.TempDir(), "pfm-previous")
	tag := strings.TrimSpace(os.Getenv(e2ePreviousTag))
	build := &previousBuild{done: make(chan struct{})}
	h.previous = build
	h.t.Cleanup(func() { <-build.done })
	go func() {
		defer close(build.done)
		build.path, build.err = fetchPreviousBinary(h.repo, clone, output, tag)
	}()
}

// previousBinary waits for the background previous-release build and fails
// the calling test with its setup error.
func (h *e2eHarness) previousBinary() string {
	h.t.Helper()
	if h.previous == nil {
		h.t.Fatal("previous release setup failed; differing paths: background build; status: never started")
	}
	<-h.previous.done
	if h.previous.err != nil {
		h.t.Fatal(h.previous.err)
	}
	return h.previous.path
}

// fetchPreviousBinary clones repo, checks out tag (the newest semantic release
// tag when empty) and builds that pfm to output.
func fetchPreviousBinary(repo, clone, output, tag string) (string, error) {
	// --shared: the clone is read only while repo lives, so it copies no object.
	if result := runGit(repo, "clone", "--shared", repo, clone); result.err != nil {
		return "", fmt.Errorf("previous release setup failed; differing paths: local clone; status: %w", result.err)
	}
	if tag == "" {
		result := runGit(clone, "tag", "--list", "v*", "--sort=-v:refname")
		if result.err != nil {
			return "", fmt.Errorf(
				"previous release setup failed; differing paths: release tags; status: %w",
				result.err,
			)
		}
		for _, candidate := range strings.Fields(result.stdout) {
			if isReleaseTag(candidate) {
				tag = candidate
				break
			}
		}
	}
	if tag == "" {
		return "", errors.New(
			"previous release setup failed; differing paths: semantic release tag; status: none found",
		)
	}
	if result := runGit(clone, "checkout", "--detach", "--quiet", tag); result.err != nil {
		return "", fmt.Errorf(
			"previous release setup failed; differing paths: checkout %s; status: %w",
			tag,
			result.err,
		)
	}
	return buildPFM(clone, output)
}
