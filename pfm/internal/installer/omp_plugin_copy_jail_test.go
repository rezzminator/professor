//go:build jail

package installer

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestOMPPluginCopyRunsWithSnapshottedCore(t *testing.T) {
	t.Parallel()
	host := newOMPPluginHost(t, "agent")
	source := filepath.Join(host.options.Home, "source")
	core := filepath.Join(source, "core", "nested", "value.ts")
	writeFixture(t, core, "export const value: string = 'original';\n")
	writeFixture(t, filepath.Join(source, "omp", "index.ts"), `import { value } from '../core/nested/value.ts';
export default () => value;
`)
	part, err := readOMPPluginPart(source)
	must(t, err)
	if part == nil {
		t.Fatal("plugin with an omp entry point produced no snapshot")
	}

	// A plugin update between reading and staging must not publish the new bytes under the old hash.
	writeFixture(t, core, "export const value: string = 'updated';\n")
	copyDir := filepath.Join(host.extensions[0], "copy")
	must(t, host.stageOMPPluginCopy(copyDir, part))

	const driver = `import assert from 'node:assert/strict';
import load from './omp/index.ts';
assert.equal(load(), 'original');
`
	command := exec.CommandContext(
		t.Context(),
		"node",
		"--experimental-strip-types",
		"--input-type=module",
		"-e",
		driver,
	)
	command.Dir = copyDir
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("run staged plugin: %v\n%s", err, output)
	}
}
