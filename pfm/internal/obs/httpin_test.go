package obs

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerRecordsMethodRouteStatusBytesAndDurationNeverTheQueryOrHeaders(t *testing.T) {
	ctx, recorder := Test(t)
	inner := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if _, err := io.Copy(io.Discard, request.Body); err != nil {
			t.Errorf("drain body: %v", err)
		}
		writer.WriteHeader(http.StatusAccepted)
		if _, err := io.WriteString(writer, "seven b"); err != nil {
			t.Errorf("write: %v", err)
		}
	})
	request := httptest.NewRequestWithContext(
		ctx, http.MethodPost, "/mcp?token=INBOUNDSECRET", strings.NewReader(`{"prompt":"sk-INBODY"}`),
	)
	request.Header.Set("Authorization", "Bearer INHEADER9")
	response := httptest.NewRecorder()
	Handler("chat-mcp", inner).ServeHTTP(response, request)
	if response.Code != http.StatusAccepted || response.Body.String() != "seven b" {
		t.Fatalf("the wrapper changed the response: %d %q", response.Code, response.Body.String())
	}

	wantRecord(t, onlyRecord(t, recorder), "http.in.request", slog.LevelInfo, fields{
		FieldComp: "http.in", "op": "request", "method": http.MethodPost, "route": "chat-mcp", "path": "/mcp",
		"status": float64(http.StatusAccepted), "bytes": float64(len("seven b")), FieldDur: logged,
	})
	noSecrets(t, recorder.Raw(), "INBOUNDSECRET", "INHEADER9", "INBODY", "token=")
}

func TestHandlerLevelsFollowTheStatusAndAnUnwrittenResponseIs200(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		inner  http.HandlerFunc
		status int
		level  slog.Level
	}{
		{"implicit 200", http.MethodGet, func(http.ResponseWriter, *http.Request) {}, http.StatusOK, slog.LevelInfo},
		{"write sets 200", http.MethodGet, func(writer http.ResponseWriter, _ *http.Request) {
			if _, err := io.WriteString(writer, "x"); err != nil {
				t.Errorf("write: %v", err)
			}
		}, http.StatusOK, slog.LevelInfo},
		{"client error warns", http.MethodGet, func(writer http.ResponseWriter, _ *http.Request) {
			writer.WriteHeader(http.StatusNotFound)
		}, http.StatusNotFound, slog.LevelWarn},
		{"a close of what is already gone informs", http.MethodDelete, func(writer http.ResponseWriter, _ *http.Request) {
			writer.WriteHeader(http.StatusNotFound)
		}, http.StatusNotFound, slog.LevelInfo},
		{"server error errors", http.MethodGet, func(writer http.ResponseWriter, _ *http.Request) {
			writer.WriteHeader(http.StatusBadGateway)
		}, http.StatusBadGateway, slog.LevelError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, recorder := Test(t)
			response := httptest.NewRecorder()
			request := httptest.NewRequestWithContext(ctx, tc.method, "/status", http.NoBody)
			Handler("probe", tc.inner).ServeHTTP(response, request)
			wantRecord(t, onlyRecord(t, recorder), "http.in.request", tc.level,
				fields{"status": float64(tc.status)})
		})
	}
}

// The MCP streamable transport flushes every SSE event: a wrapper without Flush
// would turn streaming into buffering.
func TestHandlerKeepsFlushAndUnwrapForStreamingResponses(t *testing.T) {
	ctx, recorder := Test(t)
	flushed := false
	inner := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		flusher, ok := writer.(http.Flusher)
		if !ok {
			t.Fatalf("%T does not implement http.Flusher", writer)
		}
		flusher.Flush()
		if err := http.NewResponseController(writer).Flush(); err != nil {
			t.Fatalf("ResponseController.Flush through Unwrap: %v", err)
		}
		if _, err := io.WriteString(writer, "event: ping\n\n"); err != nil {
			t.Errorf("write: %v", err)
		}
		flushed = true
	})
	response := httptest.NewRecorder()
	Handler("stream", inner).ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, "/mcp", nil))
	if !flushed || !response.Flushed {
		t.Fatalf("flush did not reach the writer: handler ran %t, recorder flushed %t", flushed, response.Flushed)
	}
	wantFields(t, onlyRecord(t, recorder), fields{"bytes": float64(len("event: ping\n\n"))})
}
