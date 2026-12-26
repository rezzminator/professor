//go:build jail

// Subject: a child of the test binary that exhausts its own file descriptors (RLIMIT_NOFILE) before the glyph read.

package themesync

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// Exhaust descriptors only in a child: stat still succeeds while the production
// stateStore.load cannot open the body. Recovery must not need a file rewrite.
func TestHerdrTabGlyphsRecoversAfterTransientBodyReadFailure(t *testing.T) {
	if os.Getenv("PFM_GLYPH_EMFILE_CHILD") != "1" {
		command := exec.Command(os.Args[0], "-test.run=^TestHerdrTabGlyphsRecoversAfterTransientBodyReadFailure$")
		command.Env = append(os.Environ(), "PFM_GLYPH_EMFILE_CHILD=1")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("glyph EMFILE child: %v\n%s", err, output)
		}
		return
	}
	testjail.PauseFlightRecorder(t)
	dir := t.TempDir()
	path := filepath.Join(dir, StateFileName)
	content := `{"enabled":true,"applied":{"pins":{"herdr":{"tabGlyphs":{"blocked":["X","Y"]}}}}}`
	noErr(t, os.WriteFile(path, []byte(content), 0o600))
	before := try(os.Stat(path))(t)
	var limit syscall.Rlimit
	noErr(t, syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit))
	limited := limit
	limited.Cur = 128
	noErr(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limited))
	var files []*os.File
	for {
		file, err := os.Open(os.DevNull)
		if errors.Is(err, syscall.EMFILE) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	_, readErr := HerdrTabGlyphs(dir)
	for _, file := range files {
		noErr(t, file.Close())
	}
	noErr(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit))
	if !errors.Is(readErr, syscall.EMFILE) {
		t.Fatalf("body open = %v, want EMFILE", readErr)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() ||
		!before.ModTime().Equal(after.ModTime()) || before.Mode() != after.Mode() {
		t.Fatalf("state identity changed: %v", err)
	}
	glyphs, err := HerdrTabGlyphs(dir)
	if err != nil || !reflect.DeepEqual(glyphs.Blocked, herdr.TabFrames{"X", "Y"}) {
		t.Fatalf("unchanged state after descriptor recovery = %+v, %v; want X/Y", glyphs, err)
	}
}
