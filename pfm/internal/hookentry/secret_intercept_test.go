package hookentry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func runSecretIntercept(t *testing.T, sidDir, session, prompt string) (stdout string, code int) {
	t.Helper()
	noReload := func(_ context.Context, args []string, _, _ io.Writer, _ config.Runtime) int {
		t.Fatalf("reload front called: %v", args)
		return 0
	}
	noSpace := func(_ context.Context, _ *config.Runtime, name string) (string, error) {
		t.Fatalf("space front called: %q", name)
		return "", nil
	}
	payload, err := json.Marshal(map[string]string{"prompt": prompt, "session_id": session})
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	runtime := config.Runtime{Paths: paths.Values{SIDDir: sidDir}}
	code = CommandIntercept(nil, bytes.NewReader(payload), &out, &errOut, runtime, noReload, noSpace)
	if errOut.Len() != 0 {
		t.Fatalf("stderr=%q, want empty", errOut.String())
	}
	return out.String(), code
}

func blockJSON(t *testing.T, reason string) string {
	t.Helper()
	encoded, err := json.Marshal(promptBlockDecision{
		Decision: "block", Reason: reason,
		HookSpecificOutput: promptBlockHookOutput{HookEventName: "UserPromptSubmit", SuppressOriginalPrompt: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded) + "\n"
}

func TestRunCommandInterceptSecret(t *testing.T) {
	const green, red, bold, muted, reset = "\x1b[32m", "\x1b[31m", "\x1b[1m", "\x1b[90m", "\x1b[0m"
	stored := func(path string, n int) string {
		return green + bold + "🔒 Secret stored — the model never saw it" + reset + "\n" +
			green + "  " + path + " (" + itoa(n) + " bytes)" + reset + "\n" +
			muted + "  Your next message tells the agent where it is." + reset
	}
	usage := red + bold + "✗ Secret not stored — usage: /secret <value>" + reset
	for _, test := range []struct {
		name, session, prompt, wantValue string // wantValue "" = nothing stored
		wantReason                       func(path string) string
	}{
		{
			name: "multi-line value with spaces and quotes is kept verbatim", session: "s1",
			prompt: "/secret  tok en \"x\"\n line2 \n", wantValue: "tok en \"x\"\n line2",
			wantReason: func(p string) string { return stored(p, len("tok en \"x\"\n line2")) },
		},
		{
			name: "newline right after the command word is the value separator", session: "s1",
			prompt: "/secret\nabc", wantValue: "abc",
			wantReason: func(p string) string { return stored(p, 3) },
		},
		{
			name: "empty value is refused with the usage line", session: "s1", prompt: "/secret   ",
			wantReason: func(string) string { return usage },
		},
		{
			name: "missing session id is refused", session: "", prompt: "/secret abc",
			wantReason: func(string) string {
				return red + bold + "✗ Secret not stored — the hook payload carries no usable session_id" + reset
			},
		},
		{
			name: "path-like session id is refused", session: "../x", prompt: "/secret abc",
			wantReason: func(string) string {
				return red + bold + "✗ Secret not stored — the hook payload carries no usable session_id" + reset
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			cleared := recordPromptClears(t)
			sid := t.TempDir()
			out, code := runSecretIntercept(t, sid, test.session, test.prompt)
			path := filepath.Join(sid, "secrets", test.session, "secret-1")
			if code != 0 || out != blockJSON(t, test.wantReason(path)) {
				t.Fatalf("exit=%d stdout=%q\nwant %q", code, out, blockJSON(t, test.wantReason(path)))
			}
			if len(*cleared) != 1 {
				t.Fatalf("input box clears = %q, want one", *cleared)
			}
			got, err := os.ReadFile(path)
			if test.wantValue == "" {
				if err == nil {
					t.Fatalf("%s written, want nothing stored", path)
				}
				if _, serr := os.Stat(filepath.Join(sid, "secrets")); test.session == "s1" && serr == nil {
					t.Fatalf("secrets dir created for a refused empty value")
				}
				return
			}
			if err != nil || string(got) != test.wantValue {
				t.Fatalf("%s = %q (err %v), want %q", path, got, err, test.wantValue)
			}
			for dir, mode := range map[string]os.FileMode{
				path: 0o600, filepath.Dir(path): 0o700, filepath.Dir(filepath.Dir(path)): 0o700,
				filepath.Join(filepath.Dir(path), "pending"): 0o600,
			} {
				info, err := os.Stat(dir)
				if err != nil || info.Mode().Perm() != mode {
					t.Fatalf("%s mode = %v (err %v), want %v", dir, info.Mode().Perm(), err, mode)
				}
			}
			if strings.Contains(out, test.wantValue) {
				t.Fatalf("block JSON holds the value: %q", out)
			}
		})
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestRunCommandInterceptSecretPendingNotice(t *testing.T) {
	recordPromptClears(t)
	sid := t.TempDir()
	runSecretIntercept(t, sid, "s1", "/secret one")
	second, _ := runSecretIntercept(t, sid, "s1", "/secret two!")
	p1, p2 := filepath.Join(sid, "secrets", "s1", "secret-1"), filepath.Join(sid, "secrets", "s1", "secret-2")
	if !strings.Contains(second, p2+" (4 bytes)") {
		t.Fatalf("second secret not stored as secret-2: %q", second)
	}
	if got, _ := os.ReadFile(p2); string(got) != "two!" {
		t.Fatalf("secret-2 = %q, want two!", got)
	}
	note := func(p, n string) string {
		return "The user stored a secret with /secret; its value never reached you. File: " + p + " (" + n + " bytes). " +
			"Never read, cat, print, grep or echo this file or its value, and never write the value into any file; " +
			"use it only by shell substitution inside a command whose output cannot show it, e.g. " +
			`curl -H "Authorization: Bearer $(cat ` + p + `)" … or API_KEY="$(cat ` + p + `)" some-tool. ` +
			"It lives in temp storage and is gone after a reboot."
	}
	wantContext := note(p1, "3") + "\n\n" + note(p2, "4")
	encoded, err := json.Marshal(struct {
		Output struct {
			Name    string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}{Output: struct {
		Name    string `json:"hookEventName"`
		Context string `json:"additionalContext"`
	}{"UserPromptSubmit", wantContext}})
	if err != nil {
		t.Fatal(err)
	}
	if out, _ := runSecretIntercept(t, sid, "s1", "hello"); out != string(encoded)+"\n" {
		t.Fatalf("ordinary prompt stdout=%q\nwant %q", out, string(encoded)+"\n")
	}
	if out, _ := runSecretIntercept(t, sid, "s1", "hello again"); out != "" {
		t.Fatalf("notice repeated: %q", out)
	}
	if _, err := os.Stat(filepath.Join(sid, "secrets", "s1", "pending")); err == nil {
		t.Fatal("pending file still present after the notice")
	}
	// A session id of ".." names the SID dir itself: its pending is never read or removed.
	outside := filepath.Join(sid, "pending")
	if err := os.WriteFile(outside, []byte(p1+"\t3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _ := runSecretIntercept(t, sid, "..", "hello"); out != "" {
		t.Fatalf("session .. stdout=%q, want no notice", out)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("%s gone after a session .. prompt: %v", outside, err)
	}
}

// A payload that does not decode fails open, unless it may hold a /secret
// value: then the prompt is blocked and the error, which can quote it, withheld.
func TestCommandInterceptUndecodablePayload(t *testing.T) {
	for _, test := range []struct {
		name, payload, wantStderr string
		wantCode                  int
	}{
		{
			name: "a /secret prompt is blocked", payload: `{"prompt":"/secret hunter2","session_id":`, wantCode: 2,
			wantStderr: "pfm internal command-intercept: the hook payload did not decode and may hold a /secret value, " +
				"so the prompt is blocked; the decode error is withheld as it can quote the value\n",
		},
		{
			name: "any other prompt passes", payload: `{"prompt":"hello",`, wantCode: 0,
			wantStderr: "pfm internal command-intercept: decode hook payload: unexpected EOF\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := CommandIntercept(nil, strings.NewReader(test.payload), &out, &errOut,
				config.Runtime{Paths: paths.Values{SIDDir: t.TempDir()}}, nil, nil)
			if code != test.wantCode || out.String() != "" || errOut.String() != test.wantStderr {
				t.Fatalf("exit=%d stdout=%q stderr=%q\nwant exit %d, no stdout, stderr %q",
					code, out.String(), errOut.String(), test.wantCode, test.wantStderr)
			}
		})
	}
}

func TestSecretPromptMatching(t *testing.T) {
	for prompt, want := range map[string]bool{
		"/secret abc": true, "/secret": true, " /secret\tabc ": true, "/secret\nabc": true,
		"/secretx": false, "/secretx abc": false, "secret abc": false, "/pfm:secret": false,
	} {
		if isSecretPrompt(prompt) != want || interceptedPrompt(prompt) != want {
			t.Errorf("%q: isSecretPrompt=%v interceptedPrompt=%v, want %v",
				prompt, isSecretPrompt(prompt), interceptedPrompt(prompt), want)
		}
	}
}
