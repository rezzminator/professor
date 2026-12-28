package chatmemory

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// previewWrite prints each write to a control group in place of making it.
func previewWrite(out io.Writer) func(path, text string) error {
	return func(path, text string) error {
		_, err := fmt.Fprintf(out, "would write %s to %s\n", text, path)
		return err
	}
}

// previewRunner prints each call to the user manager in place of making it, and answers that it was done.
type previewRunner struct{ out io.Writer }

func (preview previewRunner) Run(_ context.Context, argv []string, _ deps.RunOptions) (deps.RunResult, error) {
	fmt.Fprintf(preview.out, "would run: %s\n", strings.Join(argv, " "))
	return deps.RunResult{}, nil
}
