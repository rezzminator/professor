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

// A reply past the default bound but inside the report deadline reaches a patient caller; no test waits.
func TestAPatientExchangeOutlastsTheDefaultBound(t *testing.T) {
	testwait.ExactBounds(t)
	socket := serve(t, func(string) string { return `{"id":"pfm-seat","result":{"late":true}}` })
	shiftWall(t, -(ioTimeout + ioTimeout/2))
	line := got(json.Marshal(request{ID: "pfm-seat", Method: "ping", Params: struct{}{}}))(t)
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
