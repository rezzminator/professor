package doctor

import (
	"context"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/index"
)

func printOpenCodeStoreDoctor(ctx context.Context, stdout io.Writer, machine config.Config) int {
	if len(machine.OpenCodeAccounts) == 0 {
		fmt.Fprintln(stdout, "doctor: opencode store=absent")
		return 0
	}
	warnings := 0
	for _, account := range machine.OpenCodeAccounts {
		if err := index.ProbeOpenCodeStore(ctx, account.Home); err != nil {
			warnings += printRow(stdout, "doctor: opencode store=unhealthy account=%d error=%v\n", account.ID, err)
			continue
		}
		fmt.Fprintf(stdout, "doctor: opencode store=healthy account=%d\n", account.ID)
	}
	return warnings
}
