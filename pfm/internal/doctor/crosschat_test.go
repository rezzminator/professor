package doctor

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestCrosschatRowsAreItsOwnOrOneFailure(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "crosschat")
	must(t, testjail.WriteExecutableNeverRun(bin, []byte("#!/bin/sh\n"), 0o700))
	stable := filepath.Join(home, ".local", "share", "crosschat", "bin", "crosschat")
	const mend = " — fix: reinstall it with `make -C pfm host-install` in the Professor clone\n"
	for _, test := range []struct {
		name                       string
		bin                        string
		result                     deps.RunResult
		err                        error
		want                       string
		wantWarnings, wantFailures int
	}{
		{
			name: "its own rows", bin: bin,
			result: deps.RunResult{ExitCode: 1, Stdout: []byte(`[{"status":"ok","check":"binary","text":"crosschat 1"},` +
				`{"status":"WARN","check":"unjoined chats","text":"w1","fix":"crosschat join w1"},` +
				`{"status":"FAIL","check":"database","text":"locked"}]`)},
			want: "doctor: crosschat ok binary: crosschat 1\n" +
				"doctor: crosschat WARN unjoined chats: w1 — fix: crosschat join w1\n" +
				"doctor: crosschat FAIL database: locked\n",
			wantWarnings: 1, wantFailures: 1,
		},
		{
			name: "missing",
			want: "doctor: crosschat FAIL: crosschat is not usable at " + stable + ": stat " + stable +
				": no such file or directory — install it with `make -C pfm host-install` in the Professor clone\n",
			wantFailures: 1,
		},
		{
			name: "no rows", bin: bin, result: deps.RunResult{Stdout: []byte("[]")},
			want:         "doctor: crosschat FAIL: " + bin + " doctor did not answer (exit 0, <nil>): " + mend,
			wantFailures: 1,
		},
		{
			name: "crashed", bin: bin, result: deps.RunResult{ExitCode: 2, Stderr: []byte("panic\n")},
			want: "doctor: crosschat FAIL: " + bin + " doctor did not answer (exit 2, unexpected end of JSON input): panic" +
				mend,
			wantFailures: 1,
		},
		{
			name: "did not start", bin: bin, result: deps.RunResult{ExitCode: -1}, err: errors.New("exec format error"),
			want:         "doctor: crosschat FAIL: " + bin + " doctor did not answer (exit -1, exec format error): " + mend,
			wantFailures: 1,
		},
	} {
		runner := &deps.FakeRunner{}
		runner.Handle([]string{bin, "doctor", "--json"}, func(context.Context, deps.RunCall) (deps.RunResult, error) {
			return test.result, test.err
		})
		var stdout bytes.Buffer
		tally := &doctorTally{}
		printCrosschatDoctor(context.Background(), &stdout, Dependencies{
			Env:    &paths.MapEnv{HomeDir: home, Values: map[string]string{"CROSSCHAT_BIN": test.bin}},
			Runner: runner,
		}, tally)
		if stdout.String() != test.want || tally.warnings != test.wantWarnings || tally.failures != test.wantFailures {
			t.Errorf("%s: rows %q, %d warnings, %d failures; want %q, %d, %d", test.name, stdout.String(),
				tally.warnings, tally.failures, test.want, test.wantWarnings, test.wantFailures)
		}
	}
}

func TestCrosschatWiringRow(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".config", "crosschat", "settings.json")
	runtime := pfmconfig.Runtime{
		Paths:  paths.Values{Home: home, StateDB: filepath.Join(home, "pfm.db")},
		Config: pfmconfig.Config{Accounts: []pfmconfig.Account{{ID: 1, ConfigDir: filepath.Join(home, ".cc", "1")}}},
	}
	launcher := runtime.Paths.EngineLauncher("claude")
	for _, test := range []struct {
		name, file   string
		launcher     []byte
		want         string
		wantFailures int
	}{
		{
			name: "nothing wired",
			want: "doctor: crosschat_settings FAIL the launcher " + launcher + " is missing or not what install writes; " +
				settings + " does not name pfm's accounts and launchers as they are now — run pfm install --yes\n",
			wantFailures: 1,
		},
		{
			name: "no JSON", file: "{",
			want: "doctor: crosschat_settings FAIL crosschat's settings " + settings + " are not JSON pfm can add to: " +
				"unexpected end of JSON input — repair it, then run pfm install --yes\n",
			wantFailures: 1,
		},
		{
			name:     "as install writes it",
			file:     `{"engines":{"claude":{"bin":"` + launcher + `","default":"1","homes":{"1":"` + filepath.Join(home, ".cc", "1") + `"}}}}`,
			launcher: chatrouter.EngineLauncher(filepath.Join(home, ".local", "bin", "pfm"), runtime.Config, pfmengine.Claude),
			want:     "doctor: crosschat_settings ok — " + settings + " names 1 accounts and 1 launchers\n",
		},
	} {
		if test.file != "" {
			must(t, atomicfile.Write(settings, []byte(test.file), 0o600))
		}
		if test.launcher != nil {
			must(t, atomicfile.Write(launcher, test.launcher, 0o700))
		}
		var stdout bytes.Buffer
		tally := &doctorTally{}
		printCrosschatWiringDoctor(&stdout, installer.CrosschatWiringOf(&paths.MapEnv{}, runtime, 1), tally)
		if stdout.String() != test.want || tally.failures != test.wantFailures {
			t.Errorf(
				"%s: %q, %d failures; want %q, %d",
				test.name,
				stdout.String(),
				tally.failures,
				test.want,
				test.wantFailures,
			)
		}
	}
}
