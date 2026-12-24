//go:build pfmfloor

package clock

import (
	"fmt"
	"time"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// The pfm the e2e and journey suites build and drive (`-tags=pfmfloor`): every Bound starts at
// TestFloor, as testjail raises it inside a test binary, or at paths.EnvTestBoundFloor's duration: a
// server the step stopped answers nobody, so its bound has to expire, at a floor no healthy call
// reaches. No released pfm carries this file.
func init() {
	floor := TestFloor
	if text := (paths.OSEnv{}).Get(paths.EnvTestBoundFloor); text != "" {
		parsed, err := time.ParseDuration(text)
		if err != nil {
			panic(fmt.Sprintf("%s=%q: %v", paths.EnvTestBoundFloor, text, err))
		}
		floor = parsed
	}
	SetBoundFloor(floor)
}
