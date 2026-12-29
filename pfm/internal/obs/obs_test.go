package obs

import (
	"context"
	"errors"
	"log/slog"
	"testing"
)

func TestWithScopesAChatSeatEngineAndSocketOntoEveryRecord(t *testing.T) {
	ctx, recorder := Test(t)
	scoped := With(ctx, FieldChat, "cc-3", FieldSeat, 2, FieldEngine, "claude", FieldSock, "cc-3.sock")
	Logger(scoped).Info("reload.begin")
	// The unscoped context keeps its own logger: scoping is additive, never a
	// global mutation.
	Logger(ctx).Info("unscoped")

	held := records(t, recorder, 2)
	wantFields(
		t,
		held[0],
		fields{FieldChat: "cc-3", FieldSeat: float64(2), FieldEngine: "claude", FieldSock: "cc-3.sock"},
	)
	wantFields(t, held[1], fields{FieldChat: nil})
	if With(ctx) != ctx {
		t.Fatal("With(ctx) with no pairs returned a different context")
	}
}

func TestSpanLogsEntryExitDurationAndError(t *testing.T) {
	ctx, recorder := Test(t)
	end := Span(ctx, "reload.waitIdle")
	end(nil)
	failing := Span(ctx, "reload.call")
	failing(errors.New("socket refused"))

	held := records(t, recorder, 4)
	for index, want := range []string{
		"reload.waitIdle.start", "reload.waitIdle.end", "reload.call.start", "reload.call.end",
	} {
		if held[index].Message != want {
			t.Fatalf("record %d message = %q, want %q", index, held[index].Message, want)
		}
	}
	wantFields(t, held[1], fields{FieldDur: logged})
	wantRecord(t, held[3], "reload.call.end", slog.LevelError, fields{FieldErr: "socket refused"})
}

func TestLoggerWithoutAnOpenLogDiscardsInsteadOfPanicking(t *testing.T) {
	logger := Logger(context.Background())
	if logger == nil {
		t.Fatal("Logger returned nil before OpenLog")
	}
	logger.Info("nowhere")
	//nolint:staticcheck // a nil context is exactly the misuse this asserts against.
	if Logger(nil) == nil {
		t.Fatal("Logger(nil) returned nil instead of the process logger")
	}
}
