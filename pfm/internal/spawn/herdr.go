package spawn

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// HerdrRequest is the seat of a chat crosschat started in a Herdr pane, already rendered by the engine's owner.
type HerdrRequest struct {
	Choice BackendChoice
	Seat   fleetdb.Seat
	Run    fleetdb.SeatRun
	Paths  paths.Values
	// UserNamed says a user chose the seat's name, the label of its tab.
	UserNamed bool
	// Runner looks up a non-Claude native engine's binary; nil is the real one.
	Runner deps.Runner
}

// HerdrResult is the seat reserved.
type HerdrResult struct {
	Seat     fleetdb.Seat
	Warnings []string
}

var nativeSeatID = lazyregexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ReserveHerdrSeat makes the bare pane this process runs in a durable native seat, which its seat host then
// binds: the row and the recipe (the seat store refuses a pane another seat holds), and the tab's label. The
// chat stays in its pane and workspace.
func ReserveHerdrSeat(ctx context.Context, request HerdrRequest) (result HerdrResult, returnErr error) {
	choice := request.Choice
	if choice.HerdrPane == "" || choice.HerdrWorkspace == "" {
		return result, errors.New("an in-place native seat requires the caller's Herdr pane and workspace")
	}
	if err := freeHerdrPane(ctx, request.Paths, choice.HerdrSocket, choice.HerdrPane); err != nil {
		return result, err
	}
	if err := naming.ValidateLabel(request.Seat.Name); err != nil {
		return result, err
	}
	if choice.Backend != BackendHerdr || !filepath.IsAbs(choice.HerdrSocket) {
		return result, errors.New("native seat requires a verified Herdr backend and socket")
	}
	if request.Run.Binary == "" || !filepath.IsAbs(request.Run.CWD) {
		return result, errors.New("native seat requires a binary and absolute cwd")
	}
	words := append(
		append([]string{request.Run.Binary, request.Run.CWD, request.Seat.Name}, request.Run.Args...),
		request.Run.Env...)
	for _, word := range words {
		if strings.ContainsRune(word, 0) {
			return result, errors.New("native seat values cannot contain NUL")
		}
	}
	binary, err := request.EngineBinary()
	if err != nil {
		return result, err
	}
	request.Run.Binary = binary
	if err := herdr.CheckProtocol(ctx, choice.HerdrSocket); err != nil {
		return result, fmt.Errorf("native seat protocol: %w", err)
	}
	seat := request.Seat
	if seat.SeatID == "" {
		var bytes [16]byte
		if _, err := rand.Read(bytes[:]); err != nil {
			return result, fmt.Errorf("new native seat id: %w", err)
		}
		seat.SeatID = hex.EncodeToString(bytes[:])
	}
	if !nativeSeatID.MatchString(seat.SeatID) || seat.SessionID == "" {
		return result, errors.New("native seat requires a safe seat id and session id")
	}
	seat.Backend = BackendHerdr
	seat.HerdrSocket = choice.HerdrSocket
	seat.HerdrWorkspace = choice.HerdrWorkspace
	seat.HerdrPane = choice.HerdrPane
	seat.State = "live"
	seat.UpdatedAt = clock.Real.Now().Unix()
	seat.TmuxSocket = ""
	seat.TmuxPane = ""
	state := fleetdb.OpenSharedState(ctx, request.Paths)
	defer func() { returnErr = errors.Join(returnErr, state.Close()) }()
	if _, found, err := state.Seat(ctx, seat.SeatID); err != nil {
		return result, err
	} else if found {
		return result, fmt.Errorf("native seat %s already exists", seat.SeatID)
	}
	if err := state.WriteSeatRun(seat.SeatID, request.Run); err != nil {
		return result, err
	}
	if err := state.PutSeat(ctx, seat); err != nil {
		return result, errors.Join(err, state.DeleteSeatRun(seat.SeatID))
	}
	result.Seat = seat
	label := BirthTabLabel(seat.Name, request.Run.CWD)
	if err := herdr.LabelPaneTab(ctx, choice.HerdrSocket, choice.HerdrPane, label, request.UserNamed); err != nil &&
		!errors.Is(err, herdr.ErrTabNotSole) {
		// The start proceeds: the tab keeps its label until the chat's name reaches it.
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("Herdr tab of pane %s keeps its label: %v", choice.HerdrPane, err))
	}
	return result, nil
}

// BirthTabLabel is the label a chat's tab is born with, never empty: the
// chat's name, else the base name of its working directory (the project
// folder an unnamed chat runs in), each as Herdr would show it.
func BirthTabLabel(name, cwd string) string {
	folder := filepath.Base(cwd)
	for _, label := range []string{name, folder} {
		if cleaned := herdr.TabLabel(label); cleaned != "" {
			return cleaned
		}
	}
	return folder
}
