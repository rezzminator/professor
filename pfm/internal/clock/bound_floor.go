//go:build pfmfloor

package clock

// The journey's pfm (`-tags=pfmfloor`, infra/fence/journey/prepare.sh) starts at TestFloor by default:
// GOFLAGS cannot hand its install a linker -X, which the install command's own -ldflags replaces.
// A variable initializer, so it is set before bound.go's init reads it; a linked value stays.
var _ = func() bool {
	if boundFloorText == "" {
		boundFloorText = "30m"
	}
	return true
}()
