package chat

import (
	"context"
	"io"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// Verbs binds the verb functions to one process's runtime, for a surface that
// holds a handle instead of threading a runtime through every call — the MCP
// server. Each method is the package function of the same name.
type Verbs struct {
	Runtime  *pfmconfig.Runtime
	Warnings io.Writer
}

// List is chat.List over the bound runtime.
func (verbs Verbs) List(ctx context.Context, request ListRequest) (ListResult, error) {
	return List(ctx, verbs.Runtime, request, verbs.warnings())
}

func (verbs Verbs) warnings() io.Writer {
	if verbs.Warnings == nil {
		return io.Discard
	}
	return verbs.Warnings
}
