package obs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakeTripper is a RoundTripper the tests script: it answers with response
// or err and remembers the request it saw.
type fakeTripper struct {
	response *http.Response
	err      error
	seen     *http.Request
}

func (fake *fakeTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	fake.seen = request
	return fake.response, fake.err
}

// send makes one request through client and closes the answer's body.
func send(t *testing.T, ctx context.Context, client *http.Client, method, address, body string) error {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
	must(t, err)
	request.Header.Set("Authorization", "Bearer HEADERSECRET7")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	return response.Body.Close()
}

func answering(status int) *fakeTripper {
	return &fakeTripper{response: &http.Response{
		StatusCode: status, ContentLength: -1, Body: http.NoBody, Header: http.Header{},
	}}
}

func TestRoundTripperRecordsTheShapeAndNeverTheQueryHeadersOrBody(t *testing.T) {
	ctx, recorder := Test(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if _, err := io.Copy(io.Discard, request.Body); err != nil {
			t.Errorf("drain body: %v", err)
		}
		writer.WriteHeader(http.StatusCreated)
		if _, err := io.WriteString(writer, "twelve bytes"); err != nil {
			t.Errorf("write body: %v", err)
		}
	}))
	defer server.Close()
	must(t, send(t, ctx, &http.Client{Transport: RoundTripper(nil)}, http.MethodPost,
		server.URL+"/things/1?api_key=QUERYSECRET42", "sk-BODYSECRET"))
	wantRecord(t, onlyRecord(t, recorder), "http.out.request", slog.LevelInfo, fields{
		FieldComp: "http.out", "op": "request", "method": http.MethodPost,
		"host": strings.TrimPrefix(server.URL, "http://"), "path": "/things/1",
		"status": float64(http.StatusCreated), "bytes": float64(len("twelve bytes")), FieldDur: logged,
		"retries": nil, // a first attempt carries none
	})
	noSecrets(t, recorder.Raw(), "QUERYSECRET42", "HEADERSECRET7", "BODYSECRET", "api_key", "Authorization")
}

func TestRoundTripperRecordsATransportErrorWithoutTheURL(t *testing.T) {
	ctx, recorder := Test(t)
	const address = "http://api.example.test/v1?token=URLSECRET"
	fake := &fakeTripper{err: &url.Error{Op: "Get", URL: address, Err: errors.New("connection refused")}}
	if err := send(t, ctx, &http.Client{Transport: RoundTripper(fake)}, http.MethodGet, address, ""); err == nil {
		t.Fatal("the wrapped error vanished")
	}
	if fake.seen == nil {
		t.Fatal("the wrapper never called the next RoundTripper")
	}
	wantRecord(t, onlyRecord(t, recorder), "http.out.request", slog.LevelError,
		fields{FieldErr: "Get: connection refused", "host": "api.example.test", "status": nil})
	noSecrets(t, recorder.Raw(), "URLSECRET")
}

func TestRoundTripperCapsALongErrorAtTheFieldLimit(t *testing.T) {
	ctx, recorder := Test(t)
	long := strings.Repeat("x", MaxValueBytes+952)
	client := &http.Client{Transport: RoundTripper(&fakeTripper{err: errors.New(long)})}
	if err := send(t, ctx, client, http.MethodGet, "http://cap.example.test/", ""); err == nil {
		t.Fatal("the wrapped error vanished")
	}
	got, _ := onlyRecord(t, recorder).Field(FieldErr)
	if text, want := runs(fmt.Sprint(got)), "{2048×x}…(truncated 952 bytes)"; text != want {
		t.Fatalf("err = %q, want %q", text, want)
	}
}

func TestRoundTripperWarnsOnAClientErrorStatusAndRecordsTheRetryOrdinal(t *testing.T) {
	ctx, recorder := Test(t)
	client := &http.Client{Transport: RoundTripper(answering(http.StatusNotFound))}
	must(t, send(t, Retry(ctx, 2), client, http.MethodGet, "http://warn.example.test/missing", ""))
	wantRecord(t, onlyRecord(t, recorder), "http.out.request", slog.LevelWarn,
		fields{"status": float64(http.StatusNotFound), "bytes": float64(-1), "retries": float64(2)})
}

func TestWrapClientKeepsEveryPolicyByIdentityAndWrapsOnce(t *testing.T) {
	jar, err := cookiejar.New(nil)
	must(t, err)
	redirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	custom := &fakeTripper{}
	client := &http.Client{Transport: custom, CheckRedirect: redirect, Jar: jar, Timeout: 7 * time.Second}

	wrapped := WrapClient(client)
	if wrapped != client {
		t.Fatal("WrapClient returned a different client: the caller's policy object was replaced")
	}
	if reflect.ValueOf(client.CheckRedirect).Pointer() != reflect.ValueOf(redirect).Pointer() {
		t.Fatal("CheckRedirect changed identity")
	}
	if client.Jar != jar {
		t.Fatal("Jar changed identity")
	}
	if client.Timeout != 7*time.Second {
		t.Fatalf("Timeout = %s, want 7s", client.Timeout)
	}
	tripper, ok := client.Transport.(*outboundTripper)
	if !ok {
		t.Fatalf("Transport = %T, want the http.out wrapper", client.Transport)
	}
	if tripper.next != http.RoundTripper(custom) {
		t.Fatal("the custom transport is not the one the wrapper calls")
	}
	if WrapClient(client).Transport != http.RoundTripper(tripper) {
		t.Fatal("a second WrapClient wrapped the wrapper: every request would log twice")
	}
	if RoundTripper(tripper) != http.RoundTripper(tripper) {
		t.Fatal("RoundTripper re-wrapped an already wrapped transport")
	}
	if fresh := WrapClient(nil); fresh == nil || fresh.Transport == nil {
		t.Fatal("WrapClient(nil) did not hand back a usable wrapped client")
	}
}

func TestRoundTripperWithNilNextUsesTheDefaultTransport(t *testing.T) {
	ctx, _ := Test(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, http.NoBody)
	must(t, err)
	response, err := RoundTripper(nil).RoundTrip(request)
	if err != nil || response.Body.Close() != nil || response.StatusCode != http.StatusNoContent {
		t.Fatalf("round trip = %v, %v; want 204 through the default transport", response, err)
	}
}

// A package test that never opened a log gets a working client, not a panic.
func TestRoundTripperBeforeAnyLogIsOpenStaysSilent(t *testing.T) {
	client := &http.Client{Transport: RoundTripper(answering(http.StatusOK))}
	if err := send(t, context.Background(), client, http.MethodGet, "http://quiet.example.test/", ""); err != nil {
		t.Fatalf("round trip = %v", err)
	}
}

func TestRoundTripperWarnsOnAPresenceTransportFailure(t *testing.T) {
	ctx, recorder := Test(t)
	cause := errors.New("connection refused")
	request, err := http.NewRequestWithContext(Presence(ctx), http.MethodGet, "http://probe.example.test/", http.NoBody)
	must(t, err)
	response, err := RoundTripper(&fakeTripper{err: cause}).RoundTrip(request)
	if response != nil || !errors.Is(err, cause) {
		t.Fatalf("response=%v err=%v, want the cause alone", response, err)
	}
	wantRecord(t, onlyRecord(t, recorder), "http.out.request", slog.LevelWarn, fields{FieldErr: cause.Error()})
}

func TestRoundTripperInformsOnACloseOfWhatIsAlreadyGone(t *testing.T) {
	ctx, recorder := Test(t)
	client := &http.Client{Transport: RoundTripper(answering(http.StatusNotFound))}
	must(t, send(t, ctx, client, http.MethodDelete, "http://close.example.test/session", ""))
	wantRecord(t, onlyRecord(t, recorder), "http.out.request", slog.LevelInfo,
		fields{"status": float64(http.StatusNotFound), "bytes": float64(-1)})
}
