//go:build jail

package workbench

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The loader runs the crosschat Claude Code runs: the directory of a directory marketplace, never the
// snapshot its install record names, which stays old while the version stays the same.
func TestOpenCodeCrosschatLoaderRunsTheCopyClaudeRuns(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("OpenCode plugin fixtures require node: %v", err)
	}
	const driver = `const module = await import(process.argv[1])
process.stdout.write(JSON.stringify(await module.PfmCrosschat({})))`
	for _, row := range []struct {
		name, marketplace, want string
		installed               bool
	}{
		{name: "a directory marketplace", marketplace: "directory", installed: true, want: `{"copy":"live"}`},
		{name: "a GitHub marketplace", marketplace: "github", installed: true, want: `{"copy":"snapshot"}`},
		{name: "no marketplace record", installed: true, want: `{"copy":"snapshot"}`},
		{name: "not installed", marketplace: "directory", want: `{}`},
	} {
		t.Run(row.name, func(t *testing.T) {
			root := t.TempDir()
			write := func(body string, parts ...string) string {
				path := filepath.Join(append([]string{root}, parts...)...)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
				return path
			}
			for copy, dir := range map[string]string{"live": "live/plugins/crosschat", "snapshot": "snapshot"} {
				write(`{"type":"module"}`, dir, "package.json")
				module := fmt.Sprintf("export const CrosschatPlugin = async () => ({copy: %q})\n", copy)
				write(module, dir, "opencode.js")
			}
			write(`{"plugins":[{"name":"crosschat","source":"./plugins/crosschat"}]}`,
				"live", ".claude-plugin", "marketplace.json")
			installs := `{"plugins":{}}`
			if row.installed {
				installs = fmt.Sprintf(`{"plugins":{"crosschat@professor":[{"scope":"user","installPath":%q}]}}`,
					filepath.Join(root, "snapshot"))
			}
			record := write(installs, "claude", "plugins", "installed_plugins.json")
			if row.marketplace != "" {
				write(fmt.Sprintf(`{"professor":{"source":{"source":%q,"path":%q}}}`, row.marketplace,
					filepath.Join(root, "live")), "claude", "plugins", "known_marketplaces.json")
			}
			staged := filepath.Join(root, "crosschat.mjs")
			if err := StageOpenCodeCrosschatPlugin(staged, record); err != nil {
				t.Fatal(err)
			}
			got, err := exec.Command(node, "--input-type=module", "-e", driver, staged).CombinedOutput()
			if err != nil || string(got) != row.want {
				t.Fatalf("the loader ran %s (%v), want %s", got, err, row.want)
			}
		})
	}
}
