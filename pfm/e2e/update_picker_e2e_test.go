//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestOlderPFMDiscoversUpdateThenPickerLaunchesGuidedEngine(t *testing.T) {
	t.Parallel()
	requireE2EFence(t)
	for _, binary := range []string{"go", "tmux", "zsh"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Fatalf("update-picker e2e needs %s: %v", binary, err)
		}
	}

	root := t.TempDir()
	home := filepath.Join(root, "home")
	professor := filepath.Join(home, ".professor")
	binDir := filepath.Join(root, "bin")
	configDir := filepath.Join(home, ".cc", "1")
	codexHome := filepath.Join(home, ".codex")
	opencodeHome := filepath.Join(home, ".local", "share", "opencode")
	managed := filepath.Join(home, ".local", "share", "pfm", "install")
	state := filepath.Join(root, "state")
	// Darwin limits Unix-domain socket paths to 104 bytes. Go's testing temp
	// directory is already long there, so keep tmux's socket root explicitly
	// short while leaving every other fixture inside the test jail.
	tmuxBase, err := os.MkdirTemp("/tmp", "pfm-update-tmux-")
	if err != nil {
		t.Fatalf("create short tmux socket root: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(tmuxBase); err != nil {
			t.Errorf("remove short tmux socket root: %v", err)
		}
	})
	tmuxDir := filepath.Join(tmuxBase, "tmux-"+strconv.Itoa(os.Getuid()))
	for _, dir := range []string{
		home, professor, binDir, configDir, codexHome, opencodeHome, managed, state, tmuxDir,
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(opencodeHome, "opencode.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// The launched engine's zsh is a user's shell with its startup files: with
	// none, zsh-newuser-install holds a non-root shell's first prompt, and the
	// system zshrc's compinit asks about insecure directories where an fpath
	// directory is writable by others (GitHub's hosted runner).
	for name, body := range map[string]string{".zshrc": "# update-picker fixture\n", ".zshenv": "skip_global_compinit=1\n"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(
		filepath.Join(configDir, ".credentials.json"),
		[]byte(`{"claudeAiOauth":{"accessToken":"fixture-token"}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(codexHome, "auth.json"),
		[]byte(`{"tokens":{"access_token":"fixture-token","account_id":"fixture-account"}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(managed, "source-repo"), []byte(professor+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(home, "pfm.config.json")
	configuration := map[string]any{
		"version": pfmconfig.Version,
		"accounts": []map[string]any{{
			"id": 1, "configDir": configDir,
		}},
		"codex": map[string]any{
			"homes": []map[string]any{{"id": 1, "home": codexHome}},
		},
		"ask": map[string]any{"engine": "claude"},
	}
	configRaw, err := json.Marshal(configuration)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, configRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	packageDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	moduleRoot := filepath.Dir(packageDir)
	oldPFM := filepath.Join(binDir, "pfm")
	if err := testjail.GoBuild(
		moduleRoot,
		oldPFM,
		"./cmd/pfm",
		"-ldflags",
		"-X main.version=v0.61.1 "+testjail.BoundFloorLinkFlag,
	); err != nil {
		t.Fatalf("build older pfm: %v", err)
	}

	proof := filepath.Join(root, "engine-proof")
	fakeCodex := "#!/bin/sh\n" +
		"case \"$*\" in *'Professor v'*) ;; *) echo codex-cli 0.200.0; exit 0 ;; esac\n" + // pfm's own probes
		// The proof lands whole (temp file, then rename): the test polls for a
		// non-empty file and must never read it between the two writes.
		"{ printf 'cwd=%s\\n' \"$PWD\"; printf 'args=%s\\n' \"$*\"; } > \"$PFM_UPDATE_LAUNCH_PROOF.tmp\"\n" +
		"mv \"$PFM_UPDATE_LAUNCH_PROOF.tmp\" \"$PFM_UPDATE_LAUNCH_PROOF\"\n" +
		testwait.Hold + "\n"
	if err := testjail.WriteExecutable(filepath.Join(binDir, "codex"), []byte(fakeCodex), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, engine := range []string{"opencode"} {
		stub := "#!/bin/sh\nprintf 'unexpected engine=" + engine + "\\n' > \"$PFM_UPDATE_LAUNCH_PROOF\"\n" +
			testwait.Hold + "\n"
		if err := testjail.WriteExecutable(filepath.Join(binDir, engine), []byte(stub), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	lookupStarted := make(chan struct{}, 1)
	releaseLookup := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodHead {
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		select {
		case lookupStarted <- struct{}{}:
		default:
		}
		<-releaseLookup
		writer.Header().Set("Location", "/rezzminator/professor/releases/tag/v0.61.2")
		writer.WriteHeader(http.StatusFound)
	}))
	defer server.Close()
	lookupReleased := false
	defer func() {
		if !lookupReleased {
			close(releaseLookup)
		}
	}()

	environment := replaceUpdateE2EEnv(os.Environ(), map[string]string{
		"HOME":                     home,
		"PATH":                     binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"TERM":                     "xterm-256color",
		"TMUX":                     "",
		"TMUX_TMPDIR":              tmuxBase,
		"PFM_UPDATE_CHECK_OFFLINE": "",
		"PFM_HOME":                 home,
		"PFM_CONFIG":               configPath,
		"PFM_CACHE_DB":             filepath.Join(state, "pfm-cache.db"),
		"PFM_STATE_DB":             filepath.Join(state, "shared.db"),
		"PFM_SID_DIR":              filepath.Join(root, "sid"),
		"PFM_CLAUDE_ROOTS":         filepath.Join(root, "claude"),
		"PFM_CODEX_ROOT":           codexHome,
		"PFM_OPENCODE_ROOT":        opencodeHome,
		"PFM_TMUX_DIR":             tmuxDir,
		"PFM_PROC_ROOT":            filepath.Join(root, "proc"),
		"PFM_CGROUP_ROOT":          filepath.Join(root, "cgroup"),
		"PFM_UPDATE_LATEST_URL":    server.URL,
		"PFM_UPDATE_LAUNCH_PROOF":  proof,
		"CROSSCHAT_BIN":            filepath.Join(filepath.Dir(os.Getenv(e2eMockEngineEnv)), "crosschat"),
		"CROSSCHAT_HOME":           filepath.Join(root, "crosschat"),
	})
	for _, dir := range []string{
		filepath.Join(root, "sid"), filepath.Join(root, "claude"),
		filepath.Join(root, "proc"), filepath.Join(root, "cgroup"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	firstSocket := "update-first-" + strconv.Itoa(os.Getpid())
	secondSocket := "update-second-" + strconv.Itoa(os.Getpid())
	for _, socket := range []string{firstSocket, secondSocket} {
		socket := socket
		t.Cleanup(func() {
			command := exec.Command("tmux", "-L", socket, "kill-server")
			command.Env = environment
			_ = command.Run()
		})
	}
	startUpdatePickerE2E(t, firstSocket, oldPFM, environment)
	first := waitForUpdatePickerScreen(t, firstSocket, environment, func(screen string) bool {
		return strings.Contains(screen, "pfm") && strings.Contains(screen, "Claude")
	})
	if strings.Contains(first, "PROFESSOR UPDATE") {
		t.Fatalf("first invocation consumed its own background result:\n%s", first)
	}
	testwait.Receive(t, "the detached update lookup to reach the controlled release server", lookupStarted)
	if err := sendUpdatePickerKey(firstSocket, environment, "Escape"); err != nil {
		t.Fatal(err)
	}
	close(releaseLookup)
	lookupReleased = true
	cache := filepath.Join(state, "update-check.json")
	waitForUpdateE2EFile(t, "the background update lookup to persist the next-invocation cache", cache)

	startUpdatePickerE2E(t, secondSocket, oldPFM, environment)
	second := waitForUpdatePickerScreen(t, secondSocket, environment, func(screen string) bool {
		return strings.Contains(screen, "PROFESSOR UPDATE") &&
			strings.Contains(screen, "v0.61.2") &&
			strings.Contains(screen, "Claude") &&
			strings.Contains(screen, "Codex") &&
			strings.Contains(screen, "OpenCode")
	})
	if strings.Index(second, "PROFESSOR UPDATE") > strings.Index(second, "New") && strings.Contains(second, "New") {
		t.Fatalf("update banner did not lead the new-chat row:\n%s", second)
	}
	if err := sendUpdatePickerKey(secondSocket, environment, "Right"); err != nil {
		t.Fatal(err)
	}
	selectedCodex := waitForUpdatePickerScreen(t, secondSocket, environment, func(screen string) bool {
		return strings.Contains(screen, "◖ Codex ◗")
	})
	if !strings.Contains(selectedCodex, "[ Claude ]") || !strings.Contains(selectedCodex, "[ OpenCode ]") {
		t.Fatalf("engine carousel after Right is incomplete:\n%s", selectedCodex)
	}
	if err := sendUpdatePickerKey(secondSocket, environment, "Enter"); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the update banner click to launch the selected engine", func() (bool, string) {
		if info, err := os.Stat(proof); err == nil && info.Size() != 0 {
			return true, ""
		}
		command := exec.Command("tmux", "-L", secondSocket, "capture-pane", "-p", "-J", "-S", "-200", "-t", "picker")
		command.Env = environment
		screen, err := command.CombinedOutput()
		if strings.Contains(string(screen), "PFM_RC=") {
			t.Fatalf("the picker ended before it launched the engine:\n%s", screen)
		}
		return false, fmt.Sprintf("no launch proof; screen (%v):\n%s", err, screen)
	})
	launched, err := os.ReadFile(proof)
	if err != nil {
		t.Fatal(err)
	}
	launch := string(launched)
	for _, want := range []string{
		"cwd=" + professor,
		"Professor v0.61.2 is available",
		"then ask with AskUserQuestion whether to update now",
		"5. Ask which projects to update.",
		"pfm update --to v0.61.2",
	} {
		if !strings.Contains(launch, want) {
			t.Fatalf("launched Codex proof %q lacks %q", launch, want)
		}
	}
	t.Logf(
		"UPDATE_PICKER first-run-nonblocking=true next-run-banner=true selected=Codex cwd=%s approval-first=true",
		professor,
	)
}

func startUpdatePickerE2E(t *testing.T, socket, pfm string, environment []string) {
	t.Helper()
	commandLine := updateE2EShellQuote(pfm) + " ls --no-sky; " +
		"rc=$?; printf '\\nPFM_RC=%s\\n' \"$rc\"; " + testwait.Hold
	command := exec.Command(
		"tmux", "-L", socket, "-f", "/dev/null",
		"new-session", "-d", "-x", "150", "-y", "30", "-s", "picker", commandLine,
	)
	command.Env = environment
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("start update picker: %v: %s", err, output)
	}
}

func waitForUpdatePickerScreen(t *testing.T, socket string, environment []string, ready func(string) bool) string {
	t.Helper()
	var last string
	testwait.Until(t, "the picker screen to reach the expected state", func() (bool, string) {
		command := exec.Command("tmux", "-L", socket, "capture-pane", "-p", "-J", "-S", "-200", "-t", "picker")
		command.Env = environment
		output, err := command.Output()
		if err == nil {
			last = string(output)
			if ready(last) {
				return true, last
			}
		}
		return false, "last screen:\n" + last
	})
	return last
}

func sendUpdatePickerKey(socket string, environment []string, key string) error {
	command := exec.Command("tmux", "-L", socket, "send-keys", "-t", "picker", key)
	command.Env = environment
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("send %s: %w: %s", key, err, output)
	}
	return nil
}

func waitForUpdateE2EFile(t *testing.T, condition, path string) {
	t.Helper()
	testwait.Until(t, condition, func() (bool, string) {
		info, err := os.Stat(path)
		if err != nil {
			return false, path + ": " + err.Error()
		}
		return info.Size() != 0, path + " is empty"
	})
}

func replaceUpdateE2EEnv(base []string, values map[string]string) []string {
	result := make([]string, 0, len(base)+len(values))
	for _, entry := range base {
		name, _, found := strings.Cut(entry, "=")
		if found {
			if _, replaced := values[name]; replaced {
				continue
			}
		}
		result = append(result, entry)
	}
	for name, value := range values {
		result = append(result, name+"="+value)
	}
	return result
}

func updateE2EShellQuote(value string) string {
	var output bytes.Buffer
	output.WriteByte('\'')
	output.WriteString(strings.ReplaceAll(value, "'", "'\\''"))
	output.WriteByte('\'')
	return output.String()
}
