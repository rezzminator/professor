package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
)

const (
	ompTemplateAsset = "omp/SYSTEM_TEMPLATE.md"
	ompTemplateMark  = "{# pfm-owned." // in the template alone: one without it is the user's
)

// wireOMPUI stages omp's settings, shortened system prompt and commands.
func (installer *engine) wireOMPUI(ctx context.Context) error {
	failed := installer.wireOMPSettings(ctx)
	for _, home := range installer.ompHomesPresent() {
		failed = errors.Join(failed, installer.wireOMPTemplate(home), installer.wireOMPCommands(home))
	}
	return failed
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
