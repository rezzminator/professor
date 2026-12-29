//go:build e2e

package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestUpdateOnAHostWithoutCrosschatE2E lets the previous release, which knew no crosschat, update a host
// that has none and no $CROSSCHAT_BIN: the candidate's install has to put the binary in place, through
// the plugin's real launcher, before the doctor that would roll the update back. The release the launcher
// downloads is served from a folder, holding the suite's crosschat.
func TestUpdateOnAHostWithoutCrosschatE2E(t *testing.T) {
	t.Parallel()
	requireE2EFence(t)
	holdUpgradeSlot(t)
	tags := releaseTagsNewestFirst(t)
	tag := releaseTagFor(t, tags, e2ePreviousTag, 0)
	candidate := upgradeCandidateTag(t, tags)
	version := strings.TrimPrefix(candidate, "v")
	root, _, _ := sourceRepoRoot(t)
	launcher, err := os.ReadFile(
		filepath.Join(root, "plugins", "crosschat", "plugins", "crosschat", "libexec", "crosschat"),
	)
	if err != nil {
		t.Fatalf("read the crosschat plugin's launcher (is the submodule checked out?): %v", err)
	}
	built, err := os.ReadFile(filepath.Join(filepath.Dir(os.Getenv(e2eMockEngineEnv)), "crosschat"))
	if err != nil {
		t.Fatal(err)
	}

	releases := t.TempDir()
	// The launcher picks its asset by this host's system and processor, so the folder serves them all.
	sum := sha256.Sum256(built)
	var sums strings.Builder
	files := map[string][]byte{}
	for _, system := range []string{"linux", "darwin"} {
		for _, processor := range []string{"amd64", "arm64"} {
			asset := fmt.Sprintf("crosschat_%s_%s_%s", version, system, processor)
			sums.WriteString(hex.EncodeToString(sum[:]) + "  " + asset + "\n")
			files[filepath.Join(releases, "v"+version, asset)] = built
		}
	}
	served, err := filepath.Abs(filepath.Join("testdata", "github-plugins"))
	if err != nil {
		t.Fatal(err)
	}
	plugins := filepath.Join(t.TempDir(), "github-plugins")
	if err := os.CopyFS(plugins, os.DirFS(served)); err != nil {
		t.Fatal(err)
	}
	plugin := filepath.Join(plugins, "crosschat")
	for path, content := range map[string]string{
		filepath.Join(plugin, ".claude-plugin", "plugin.json"): "{\n  \"name\": \"crosschat\",\n  \"version\": \"" + version + "\"\n}\n",
		filepath.Join(plugin, "libexec", "SHA256SUMS"):         sums.String(),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files[filepath.Join(plugin, "libexec", "crosschat")] = launcher
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := testjail.WriteExecutable(path, content, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	h, home := installShapedBase(t, tag, tag, candidate, nil, func(h *e2eHarness, home string) {
		h.extraEnv = map[string]string{"CROSSCHAT_BIN": "", "CROSSCHAT_RELEASE_BASE": "file://" + releases}
		// The Claude stub names the folder standing in for GitHub's plugins; this host's serves crosschat.
		stub := filepath.Join(home, ".local", "share", "claude", "versions", "2.1.238")
		body, err := os.ReadFile(stub)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), served) {
			t.Fatalf("the Claude stub %s does not name %s", stub, served)
		}
		if err := testjail.WriteExecutable(
			stub,
			[]byte(strings.ReplaceAll(string(body), served, plugins)),
			0o700,
		); err != nil {
			t.Fatal(err)
		}
	})
	link := filepath.Join(home, "crosschat", "bin", "crosschat")
	if _, err := os.Lstat(link); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the %s host already has a crosschat at %s (%v)", tag, link, err)
	}
	result := h.pfm(home, "update", "--to", candidate, "--repo", h.repo)
	h.requireSuccess("update of a host without crosschat from "+tag, result)
	t.Log(result.stdout + result.stderr)
	h.requireVersion(home, candidate)
	if target, err := os.Readlink(link); err != nil || target != version+"/crosschat" {
		t.Fatalf("after the update %s names %q (%v), want %s/crosschat", link, target, err, version)
	}
	h.requireInstalledDoctor(h.pfm(home, "doctor"))
}
