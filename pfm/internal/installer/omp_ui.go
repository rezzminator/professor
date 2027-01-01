package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	harnessprompts "github.com/rezzminator/professor/pfm/harness-prompts"
	"github.com/rezzminator/professor/pfm/internal/atomicfile"
)

const (
	ompTemplateAsset = "omp/SYSTEM_TEMPLATE.md"
	ompTemplateMark  = "{# pfm-owned." // in the template alone: one without it is the user's

	ompAppendName = "APPEND_SYSTEM.md" // omp adds this file of a home to the chat's prompt, never to a sub-agent's
	ompAppendPart = "pfm/" + harnessprompts.DirName + "/omp/professor.md"
)

// wireOMPUI stages omp's settings, shortened system prompt, appended prompt and commands.
func (installer *engine) wireOMPUI(ctx context.Context) error {
	failed := installer.wireOMPSettings(ctx)
	homes := installer.ompHomesPresent()
	for _, home := range homes {
		failed = errors.Join(failed, installer.wireOMPTemplate(home), installer.wireOMPCommands(home))
	}
	for _, home := range ompHomesDistinct(homes, ompAppendName) {
		failed = errors.Join(failed, installer.wireOMPAppend(filepath.Join(home, ompAppendName)))
	}
	return failed
}

// wireOMPAppend links path to the clone's omp prompt, or removes that link on
// uninstall. The link tells pfm's from the user's, so the prompt itself needs
// no mark; a file of the user's stays unless it holds the very same text.
func (installer *engine) wireOMPAppend(path string) error {
	target, linked := resolvedLink(path)
	ours := linked && strings.HasSuffix(filepath.ToSlash(target), "/"+ompAppendPart)
	if installer.options.Mode == ModeUninstall {
		if !ours {
			return nil
		}
		return installer.change("remove "+path, func() error { return os.Remove(path) })
	}
	repo, err := installer.globalSourceRepoRoot()
	if err != nil {
		return fmt.Errorf("resolve the source of omp's %s: %w", ompAppendName, err)
	}
	source := filepath.Join(repo, filepath.FromSlash(ompAppendPart))
	want, err := os.ReadFile(source)
	if errors.Is(err, fs.ErrNotExist) {
		installer.skip(fmt.Sprintf("omp %s: no %s in %s", ompAppendName, ompAppendPart, repo))
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the source of omp's %s: %w", ompAppendName, err)
	}
	if ours && target == source {
		installer.ok(path)
		return nil
	}
	_, err = os.Lstat(path)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect omp file %s: %w", path, err)
	}
	if exists && !ours {
		current, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("read omp file %s: %w", path, err)
		}
		if err != nil || !bytes.Equal(current, want) {
			installer.warn(fmt.Sprintf("keep %s as it is: pfm did not write it", path), nil)
			return nil
		}
	}
	return installer.change("link "+path+" -> "+source, func() error {
		if exists {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
		return os.Symlink(source, path)
	})
}

// wireOMPTemplate puts the prompt omp builds its own from into home, or removes it on uninstall.
func (installer *engine) wireOMPTemplate(home string) error {
	path := filepath.Join(home, filepath.Base(ompTemplateAsset))
	if installer.options.Mode == ModeUninstall {
		return installer.convergeOMPFile(path, ompTemplateMark, nil)
	}
	want, err := readAsset(ompTemplateAsset)
	if err != nil {
		return fmt.Errorf("read embedded asset %s: %w", ompTemplateAsset, err)
	}
	return installer.convergeOMPFile(path, ompTemplateMark, want)
}

// convergeOMPFile brings path, a file of an omp home, to want, or removes it
// when want is nil. With mark, a file that does not hold it is the user's and kept.
func (installer *engine) convergeOMPFile(path, mark string, want []byte) error {
	current, err := os.ReadFile(path)
	exists := err == nil
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("read omp file %s: %w", path, err)
	case exists && !bytes.Contains(current, []byte(mark)):
		installer.warn(fmt.Sprintf("keep %s as it is: pfm did not write it", path), nil)
		return nil
	case want == nil && !exists:
		return nil
	case want == nil:
		return installer.change("remove "+path, func() error { return os.Remove(path) })
	case exists && bytes.Equal(current, want):
		installer.ok(path)
		return nil
	}
	return installer.change(changeDescription(path, exists), func() error {
		return atomicfile.Write(path, want, 0o644)
	})
}
