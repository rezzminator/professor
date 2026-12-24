package doctor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// cloneWithUninitialised is a source clone under home whose plugins/ is root,
// whose marketplace lists names, and which registers the submodule plugins/{waiting},
// its checkout taken out of root.
func cloneWithUninitialised(t *testing.T, home, root string, names []string, waiting string) string {
	t.Helper()
	clone := filepath.Join(home, "clone")
	if err := os.RemoveAll(filepath.Join(root, waiting)); err != nil {
		t.Fatal(err)
	}
	entries := make([]any, 0, len(names))
	for _, name := range names {
		entries = append(entries, map[string]any{"name": name, "source": "./plugins/" + name})
	}
	marketplace, err := json.Marshal(map[string]any{"name": "professor", "plugins": entries})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(clone, ".claude-plugin"), 0o700); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{
		filepath.Join(".claude-plugin", "marketplace.json"): string(marketplace),
		".gitmodules": "path = plugins/" + waiting + "\n",
	} {
		if err := os.WriteFile(filepath.Join(clone, file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(root, filepath.Join(clone, "plugins")); err != nil {
		t.Fatal(err)
	}
	return clone
}
