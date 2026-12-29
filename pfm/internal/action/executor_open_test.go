package action

import (
	"context"
	"testing"
)

func TestOpenNilExecutor(t *testing.T) {
	var executor *Executor
	if _, err := executor.Open(context.Background(), Request{}); err == nil {
		t.Fatal("want an error for a nil executor, got nil")
	}
}
