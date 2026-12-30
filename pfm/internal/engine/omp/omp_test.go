package omp

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestHeadlessPlannerPlansOMP(t *testing.T) {
	home := t.TempDir()
	machine := pfmconfig.Defaults(home, nil)
	machine.OMPAccounts = []pfmconfig.OMPAccount{{ID: 1, Home: home}}
	machine.OMP.Binary = "/fixture/custom-omp"
	plan, err := (HeadlessPlanner{}).Plan(action.HeadlessRequest{
		Name: "RAW", CWD: home, Home: home, PrimaryAccount: 1, Config: machine, Prompt: "Native initial task",
	})
	if err != nil || plan.Engine != pfmengine.OMP || plan.SeatRun == nil || plan.SeatRun.Binary != machine.OMP.Binary {
		t.Fatalf("omp plan = %+v, err = %v; want omp's configured binary", plan, err)
	}
}
