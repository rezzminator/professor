package installer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

const (
	handoffPlugin = "handoff-compaction"
	// ompHandoffLoader is the extension omp loads. It names the copy of the plugin's part to run.
	ompHandoffLoader = "professor-handoff.ts"
	ompHandoffEntry  = "omp/index.ts"
)

// ompHandoffCopy is the name of a staged copy, its content's hash in it.
var ompHandoffCopy = lazyregexp.MustCompile(`^professor-handoff-[0-9a-f]{12}$`)

// ompHandoffPart is what the handoff-compaction plugin holds for omp: its folders core/ and omp/.
type ompHandoffPart struct {
	copyName string
	files    []ompHandoffFile
}

// ompHandoffFile is one file of the part; path is slash-separated, from the plugin's root.
type ompHandoffFile struct {
	path    string
	content []byte
}

func (part *ompHandoffPart) loader() []byte {
	entry := `"./` + part.copyName + "/" + ompHandoffEntry + `"`
	return []byte("// Handoff compaction, from Professor's handoff-compaction plugin. Written by `pfm install`.\n" +
		"export * from " + entry + ";\nexport { default } from " + entry + ";\n")
}

// ompHandoffSource reads the part from the checkout a checkout host installs the plugin from:
// claude.pluginCheckoutRoot, else the source clone, whose submodule is pinned to pfm's own commit. Without one it says
// why and returns nil, and every home keeps what it has.
func (installer *engine) ompHandoffSource(ctx context.Context) *ompHandoffPart {
	const keeping = "handoff compaction in omp: left as it is: "
	build, _ := installer.claudePluginBuild() // the plugin step reports an unread marketplace
	target := localClaudePluginTarget(ClaudePluginTarget{Name: handoffPlugin}, build)
	if target.Uninitialised {
		if err := installer.initialiseSubmodule(ctx, build.SourceRepo, handoffPlugin); err != nil {
			installer.warn(keeping+err.Error()+" — fix: "+target.Fallback, err)
			return nil
		}
		if !installer.apply {
			return nil
		}
		target = localClaudePluginTarget(ClaudePluginTarget{Name: handoffPlugin}, build)
	}
	if !target.Local {
		installer.warn(keeping+target.Undecided+target.Fallback, nil)
		return nil
	}
	part, err := readOMPHandoffPart(target.Checkout)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		installer.warn(keeping+target.Checkout+
			" is older than its part for omp — fix: update that checkout, then pfm install --yes", err)
	case err != nil:
		installer.warn(keeping+err.Error(), err)
	default:
		return part
	}
	return nil
}

// readOMPHandoffPart reads the part from the plugin's folder root; an error wrapping fs.ErrNotExist means the plugin has none.
func readOMPHandoffPart(root string) (*ompHandoffPart, error) {
	tree, hash := os.DirFS(root), sha256.New()
	if _, err := fs.Stat(tree, ompHandoffEntry); err != nil {
		return nil, err
	}
	part := &ompHandoffPart{}
	for _, folder := range []string{"core", path.Dir(ompHandoffEntry)} {
		if err := fs.WalkDir(tree, folder, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || path.Ext(name) != ".ts" {
				return err
			}
			content, err := fs.ReadFile(tree, name)
			if err != nil {
				return err
			}
			fmt.Fprintf(hash, "%s %d\n", name, len(content))
			hash.Write(content)
			part.files = append(part.files, ompHandoffFile{path: name, content: content})
			return nil
		}); err != nil {
			return nil, fmt.Errorf("read the plugin's part for omp in %s: %w", root, err)
		}
	}
	part.copyName = "professor-handoff-" + hex.EncodeToString(hash.Sum(nil))[:12]
	return part, nil
}

// wireOMPHandoff stages part, and /handoff that imports it, into home, or removes both on uninstall. A copy is whole
// before the loader names it and goes only once no loader does, so omp always finds one; an open chat runs on what it
// has read. A nil part changes nothing.
func (installer *engine) wireOMPHandoff(home string, part *ompHandoffPart) error {
	extensions := filepath.Join(home, "extensions")
	loader := filepath.Join(extensions, ompHandoffLoader)
	if installer.options.Mode == ModeUninstall {
		if err := installer.wireOMPExtension(home, ompNewchatAsset); err != nil {
			return err
		}
		if _, err := os.Lstat(loader); err == nil {
			if err := installer.change("remove "+loader, func() error { return os.Remove(loader) }); err != nil {
				return err
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("inspect omp extension %s: %w", loader, err)
		}
		return installer.removeOMPHandoffCopies(extensions, "")
	}
	if part == nil {
		return nil
	}
	if err := installer.stageOMPHandoffCopy(filepath.Join(extensions, part.copyName), part); err != nil {
		return err
	}
	if err := installer.stageOMPHandoffLoader(loader, part.loader()); err != nil {
		return err
	}
	return errors.Join(
		installer.removeOMPHandoffCopies(extensions, part.copyName), installer.wireOMPExtension(home, ompNewchatAsset),
	)
}

// stageOMPHandoffCopy writes the files of part that dir lacks or holds damaged.
func (installer *engine) stageOMPHandoffCopy(dir string, part *ompHandoffPart) error {
	var missing []ompHandoffFile
	for _, file := range part.files {
		current, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file.path)))
		if err != nil || !bytes.Equal(current, file.content) { // one that cannot be read fails as it is written
			missing = append(missing, file)
		}
	}
	if len(missing) == 0 {
		installer.ok(dir)
		return nil
	}
	return installer.change("stage "+dir, func() error {
		for _, file := range missing {
			target := filepath.Join(dir, filepath.FromSlash(file.path))
			if err := atomicfile.Write(target, file.content, 0o644); err != nil {
				return err
			}
		}
		return nil
	})
}

func (installer *engine) stageOMPHandoffLoader(loader string, want []byte) error {
	current, err := os.ReadFile(loader)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read omp extension %s: %w", loader, err)
	}
	if bytes.Equal(current, want) {
		installer.ok(loader)
		return nil
	}
	return installer.change(changeDescription(loader, err == nil), func() error {
		return atomicfile.Write(loader, want, 0o644)
	})
}

// removeOMPHandoffCopies removes every staged copy in extensions but keep.
func (installer *engine) removeOMPHandoffCopies(extensions, keep string) error {
	entries, err := os.ReadDir(extensions)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("list omp extensions: %w", err)
	}
	var failed error
	for _, entry := range entries {
		if name := entry.Name(); name != keep && entry.IsDir() && ompHandoffCopy.MatchString(name) {
			dir := filepath.Join(extensions, name)
			failed = errors.Join(failed, installer.change("remove "+dir, func() error { return os.RemoveAll(dir) }))
		}
	}
	return failed
}
