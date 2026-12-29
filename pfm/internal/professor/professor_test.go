package professor

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

func TestStubStoreRunnerForTestSwapsAndRestoresTheStoreGit(t *testing.T) {
	root := t.TempDir()
	makeDir(t, filepath.Join(root, "templates"))
	makeDir(t, filepath.Join(root, ".git"))
	writeFile(t, filepath.Join(root, "VERSION"), "1.2.3\n")
	fake := &deps.FakeRunner{}
	fake.ScriptLookPath("git", "scripted-git", nil)
	fake.Script(
		[]string{"scripted-git", "rev-parse", "--short", "HEAD"},
		deps.RunResult{Stdout: []byte("stubbed\n")},
		nil,
	)
	previous := storeRunner
	restore := StubStoreRunnerForTest(fake)
	store, err := InspectStore(root)
	restore()
	if err != nil || store.SHA != "stubbed" {
		t.Fatalf("InspectStore() = %+v, %v; want SHA stubbed", store, err)
	}
	if storeRunner != previous {
		t.Fatalf("storeRunner after restore = %#v, want %#v", storeRunner, previous)
	}
}

// A revision git could not answer is asked again, never remembered as the store's.
func TestMemoizedStoreSHARetriesAfterAFailure(t *testing.T) {
	root := t.TempDir()
	makeDir(t, filepath.Join(root, ".git"))
	calls := 0
	fake := &deps.FakeRunner{}
	fake.ScriptLookPath("git", "scripted-git", nil)
	fake.Handle(
		[]string{"scripted-git", "rev-parse", "--short", "HEAD"},
		func(context.Context, deps.RunCall) (deps.RunResult, error) {
			calls++
			if calls == 1 {
				return deps.RunResult{}, errors.New("git is busy")
			}
			return deps.RunResult{Stdout: []byte("abc1234\n")}, nil
		},
	)
	ctx := WithStoreSHAMemo(context.Background())
	if _, err := memoizedStoreSHA(ctx, root, fake); err == nil {
		t.Fatal("the failed read reported no error")
	}
	for range 2 {
		if sha, err := memoizedStoreSHA(ctx, root, fake); err != nil || sha != "abc1234" {
			t.Fatalf("after the failure = %q, %v; want abc1234", sha, err)
		}
	}
	if calls != 2 {
		t.Fatalf("git asked %d times, want 2", calls)
	}
}
