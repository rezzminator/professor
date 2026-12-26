package chatrouter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chat"
)

func TestFindRefusesABlankExcerptBeforeAskingCrosschat(t *testing.T) {
	excerpt := filepath.Join(t.TempDir(), "excerpt.txt")
	if err := os.WriteFile(excerpt, []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	verbs, _ := over(t, acting(t))
	if _, err := verbs.Find(context.Background(), excerpt); !errors.Is(err, chat.ErrNoExcerpt) {
		t.Fatalf("Find(blank) = %v, want %v", err, chat.ErrNoExcerpt)
	}
}
