package testjail

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

var testProcessHome = paths.OSEnv{}.Get("HOME")

// BoundFloorLinkFlag is the linker flag that starts a built pfm's bounds at clock.TestFloor, as a test
// binary's start: linking alone, so the build reuses every compiled package.
var BoundFloorLinkFlag = "-X github.com/rezzminator/professor/pfm/internal/clock.boundFloorText=" +
	clock.TestFloor.String()

// pfmGCFlags opens the one GOFLAGS element a test build hands on: pfm's own compile flags, as
// infra/fence/shared.sh sets them.
const pfmGCFlags = "'-gcflags=github.com/rezzminator/professor/pfm/...="

// testBuildGoFlags is that element of ambient, quotes included, and nothing else of it.
func testBuildGoFlags(ambient string) string {
	start := strings.Index(" "+ambient, " "+pfmGCFlags)
	if start < 0 {
		return ""
	}
	end := strings.IndexByte(ambient[start+1:], '\'')
	if end < 0 {
		return ""
	}
	return ambient[start : start+end+2]
}

// GoBuild uses the same explicit build settings for standalone and shared test binaries. A build of the
// module the test was started in compiles as its go test did, so the two share compiled packages; a tree
// anywhere else is built -trimpath, which keys its cache entries by content, not by its temporary path.
func GoBuild(moduleDir, output, target string, flags ...string) error {
	args := []string{"build"}
	absolute, err := filepath.Abs(moduleDir)
	if err != nil {
		return fmt.Errorf("resolve test build directory %s: %w", moduleDir, err)
	}
	if absolute != ModuleRoot() {
		args = append(args, "-trimpath")
	}
	args = append(append(args, "-buildvcs=false"), flags...)
	args = append(args, "-o", output, target)
	goBinary, err := deps.Resolve("go")
	if err != nil {
		return fmt.Errorf("resolve go for test build: %w", err)
	}
	result, err := (deps.RealRunner{}).Run(context.Background(), append([]string{goBinary}, args...), deps.RunOptions{
		Dir: moduleDir,
		Env: append(os.Environ(),
			"CGO_ENABLED=0",
			"GOFLAGS="+testBuildGoFlags(paths.OSEnv{}.Get("GOFLAGS")),
			"GOTOOLCHAIN=local",
			"GOTELEMETRY=off",
			"HOME="+testProcessHome,
		),
	})
	if err != nil {
		return fmt.Errorf("go build %s: %w", target, err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("go build %s: exit status %d: %s%s", target, result.ExitCode, result.Stderr, result.Stdout)
	}
	return nil
}

// PFMBinary returns a validated run-wide binary or builds one for this process.
func PFMBinary(moduleDir, dir string) (string, error) {
	binary, set := paths.PrebuiltPFMBinary()
	return prebuiltOrBuild(moduleDir, dir, paths.EnvTestPFMBinary, binary, set, "pfm")
}

// MockEngineBinary returns a validated run-wide binary or builds one for this process.
func MockEngineBinary(moduleDir, dir string) (string, error) {
	binary, set := paths.PrebuiltMockEngineBinary()
	return prebuiltOrBuild(moduleDir, dir, paths.EnvTestMockEngineBinary, binary, set, "mock-engine")
}

// prebuiltOrBuild validates the binary env names, or builds ./cmd/{command} into dir.
func prebuiltOrBuild(moduleDir, dir, env, binary string, set bool, command string) (string, error) {
	if set {
		info, err := os.Stat(binary)
		if err != nil {
			return "", fmt.Errorf("%s=%q: %w", env, binary, err)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			return "", fmt.Errorf("%s=%q: not an executable regular file", env, binary)
		}
		return binary, nil
	}
	if moduleDir == "" {
		return "", fmt.Errorf(
			"build ./cmd/%s: no go.mod above the directory the test started in, and %s is unset",
			command,
			env,
		)
	}
	built := filepath.Join(dir, command)
	if err := GoBuild(moduleDir, built, "./cmd/"+command); err != nil {
		return "", err
	}
	return built, nil
}
