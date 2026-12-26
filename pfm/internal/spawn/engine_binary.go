package spawn

import (
	"fmt"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// EngineBinary is the absolute path the request's engine word runs: what a seat's recipe must hold.
func (request HerdrRequest) EngineBinary() (string, error) {
	descriptor, err := pfmengine.Lookup(pfmengine.ID(request.Seat.Engine))
	if err != nil {
		return "", err
	}
	var binary string
	if descriptor.ID == pfmengine.Claude {
		binary, err = gather.ResolveClaudeBinary(request.Paths.Home, request.Run.Binary, (paths.OSEnv{}).Get("PATH"))
	} else {
		binary, err = request.lookPath()
	}
	if err != nil {
		return "", fmt.Errorf("resolve native %s engine: %w", descriptor.LongName, err)
	}
	return binary, nil
}

// lookPath resolves the request's non-Claude native engine binary to an absolute
// path through its Runner; a nil Runner is the real one.
func (request HerdrRequest) lookPath() (string, error) {
	runner := request.Runner
	if runner == nil {
		runner = deps.RealRunner{}
	}
	binary, err := runner.LookPath(request.Run.Binary)
	if err != nil {
		return "", err
	}
	return filepath.Abs(binary)
}
