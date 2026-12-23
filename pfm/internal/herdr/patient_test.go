package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// A Herdr that answers later than the default exchange bound, yet inside the
// report deadline, still gets a patient caller's request. The wall offset puts
// the default bound in the past and the patient one ahead, so no test waits.
func TestAPatientExchangeOutlastsTheDefaultBound(t *testing.T) {
	testwait.ExactBounds(t)
	socket := serve(t, func(string) string { return `{"id":"pfm-seat","result":{"late":true}}` })
	shiftWall(t, -(ioTimeout + ioTimeout/2))
	line, err := json.Marshal(request{ID: "pfm-seat", Method: "ping", Params: struct{}{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := callOne(context.Background(), socket, line); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("default exchange = %v, want its deadline passed", err)
	}
	result, err := callOne(Patient(context.Background()), socket, line)
	if err != nil || string(result) != `{"late":true}` {
		t.Fatalf("patient exchange = %s, %v, want the late answer", result, err)
	}
	if dial, exchange := exchangeLimits(Patient(context.Background()), 2*ReportDeadline); dial != ReportDeadline ||
		exchange != 2*ReportDeadline {
		t.Fatalf("patient limits = %s, %s, want a longer request bound kept", dial, exchange)
	}
	if dial, exchange := exchangeLimits(context.Background(), time.Second); dial != dialTimeout ||
		exchange != time.Second {
		t.Fatalf("default limits = %s, %s", dial, exchange)
	}
}
