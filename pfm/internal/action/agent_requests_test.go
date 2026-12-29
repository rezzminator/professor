package action

import (
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// stressRequests are an agent's open on every account and cache choice.
func stressRequests(home string) []Request {
	machine := testMachineConfig(home)
	requests := make([]Request, 0, 6)
	for _, account := range []int{1, 2, 3} {
		for _, cache1H := range []bool{false, true} {
			requests = append(requests, Request{
				Row: compose.Row{
					Kind:      compose.Agent,
					ID:        "22222222-2222-4222-8222-222222222222",
					CWD:       "/work/project",
					ConfigDir: pfmconfig.DefaultAccountDir(home, 2),
				},
				PrimaryAccount: account,
				Cache1H:        cache1H,
				Home:           home,
				Config:         machine,
			})
		}
	}
	return requests
}
