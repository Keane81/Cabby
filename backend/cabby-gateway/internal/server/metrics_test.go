package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Keane81/Cabby/backend/cabby-gateway/internal/authclient"
	"github.com/rs/zerolog"
)

func TestHealthMetricsTrackEachOutcomeOnce(t *testing.T) {
	metrics := NewMetrics()
	assertMetric(t, metrics, "success", 0)
	assertMetric(t, metrics, "failure", 0)

	var ready atomic.Bool
	ready.Store(true)
	handler := NewRouter(ready.Load, zerolog.Nop(), metrics, nil, nil)
	request := func(method, path string) {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(method, path, nil))
	}

	request(http.MethodGet, "/healthz")
	request(http.MethodGet, "/healthz")
	ready.Store(false)
	request(http.MethodGet, "/healthz")
	request(http.MethodPost, "/healthz")
	request(http.MethodHead, "/healthz")
	request(http.MethodGet, "/unknown")
	assertMetric(t, metrics, "success", 2)
	assertMetric(t, metrics, "failure", 1)
}

func TestTechnicalMetricsHandler(t *testing.T) {
	metrics := NewMetrics()
	handler := metrics.Handler()

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d", response.Code)
	}
	if !strings.Contains(response.Header().Get("Content-Type"), "text/plain") &&
		!strings.Contains(response.Header().Get("Content-Type"), "application/openmetrics-text") {
		t.Fatalf("unexpected content type: %q", response.Header().Get("Content-Type"))
	}
	for _, request := range []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodPost, "/metrics", http.StatusMethodNotAllowed},
		{http.MethodGet, "/other", http.StatusNotFound},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(request.method, request.path, nil))
		if response.Code != request.want {
			t.Fatalf("%s %s = %d, want %d", request.method, request.path, response.Code, request.want)
		}
	}
	assertMetric(t, metrics, "success", 0)
	assertMetric(t, metrics, "failure", 0)
}

func assertMetric(t *testing.T, metrics *Metrics, outcome string, want int) {
	t.Helper()
	response := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("metrics status = %d", response.Code)
	}
	expected := "cabby_gateway_health_checks_total{outcome=\"" + outcome + "\"} " + strconv.Itoa(want)
	if !strings.Contains(response.Body.String(), expected) {
		t.Fatalf("missing metric %q in %s", expected, response.Body.String())
	}
}

// The values a cabber request carries. The published contract answers two of them back — the
// address of the account a registration creates, the access of the session it opens — so those two
// are checked where a client has no claim on them: the refusals, the log and the metrics.
const (
	leakEmail    = "leak-check@example.com"
	leakPassword = "a-plain-password-no-sink-may-repeat"
	leakAccess   = "an-access-no-sink-may-repeat"
)

// TestCabberSinksCarryNoValueOfTheRequest is SC-002, FR-004 and FR-025 on the public port: the three
// operations run through the real router, and everything the gateway writes down about them names an
// operation and an outcome and nothing of the request they were made of.
func TestCabberSinksCarryNoValueOfTheRequest(t *testing.T) {
	var logged bytes.Buffer
	metrics := NewMetrics()
	operations := &stubOperations{
		cabber:  authclient.Cabber{ID: "cabber-1", Email: leakEmail},
		session: authclient.Session{AccessToken: leakAccess, ExpiresAt: time.Unix(1_800_000_000, 0).UTC()},
	}
	handler := NewRouter(func() bool { return true }, zerolog.New(&logged), metrics, operations, nil)
	registration := `{"name":"` + cabberName + `","email":"` + leakEmail + `","password":"` + leakPassword + `"}`
	createSessionBody := `{"email":"` + leakEmail + `","password":"` + leakPassword + `"}`

	if created := serveWith(handler, http.MethodPost, pathCabbers, registration); created.Code != http.StatusCreated {
		t.Fatalf("POST /cabbers = %d: %s", created.Code, created.Body)
	}
	opened := serveWith(handler, http.MethodPost, pathCabberSession, createSessionBody)
	if opened.Code != http.StatusCreated || !strings.Contains(opened.Body.String(), leakAccess) {
		t.Fatalf("POST /cabber/session = %d %s, want the access it issued", opened.Code, opened.Body)
	}

	// Every way an operation can refuse, including the one answer the contract lets name a field. A
	// body the parser rejects is refused before the service is asked at all.
	var refusals []string
	for _, failure := range []struct {
		method, path, body string
		err                error
	}{
		{http.MethodPost, pathCabbers, `{"name":`, nil},
		{http.MethodPost, pathCabbers, registration, authclient.ErrEmailTaken},
		{http.MethodPost, pathCabbers, registration, authclient.Invalid{Field: authclient.FieldPassword, Reason: "too_short"}},
		{http.MethodPost, pathCabbers, registration, authclient.ErrUnavailable},
		{http.MethodPost, pathCabberSession, createSessionBody, authclient.ErrUnauthorized},
		{http.MethodPost, pathCabberSession, createSessionBody, authclient.ErrUnavailable},
	} {
		operations.err = failure.err
		refusal := serveWith(handler, failure.method, failure.path, failure.body)
		if refusal.Code < http.StatusBadRequest {
			t.Fatalf("%s %s = %d %s, want a refusal", failure.method, failure.path, refusal.Code, refusal.Body)
		}
		refusals = append(refusals, refusal.Body.String())
	}
	operations.err = authclient.ErrUnauthorized
	refusals = append(refusals, deleteSessionRequest(t, handler, "Bearer "+leakAccess).Body.String())
	operations.err = nil
	refusals = append(refusals, deleteSessionRequest(t, handler, "Bearer "+leakAccess).Body.String())

	digest := sha256.Sum256([]byte(leakAccess))
	values := []string{
		leakEmail, leakPassword, leakAccess,
		fmt.Sprintf("%x", digest),
		base64.RawURLEncoding.EncodeToString(digest[:]),
	}
	for _, sink := range []struct{ name, text string }{
		{"the log", logged.String()},
		{"the metrics", scrape(t, metrics)},
	} {
		for _, value := range values {
			if strings.Contains(sink.text, value) {
				t.Errorf("%s repeats a value of the request: %s", sink.name, sink.text)
			}
		}
		// The names of those values belong to the request and, in a refusal, to the field at fault. A
		// line about a request and a metric about a service have no reason to carry one (FR-004).
		for _, field := range []string{"password", "access_token"} {
			if strings.Contains(sink.text, field) {
				t.Errorf("%s names the request field %q: %s", sink.name, field, sink.text)
			}
		}
	}
	for index, text := range refusals {
		for _, value := range values {
			if strings.Contains(text, value) {
				t.Errorf("refusal %d repeats a value of the request: %s", index, text)
			}
		}
	}
}

// requestSeries reads one series of cabby_gateway_requests_total from the exposition.
func requestSeries(t *testing.T, metrics *Metrics, operation, outcome string) int {
	t.Helper()
	prefix := "cabby_gateway_requests_total{operation=\"" + operation + "\",outcome=\"" + outcome + "\"} "
	for _, line := range strings.Split(scrape(t, metrics), "\n") {
		if value, found := strings.CutPrefix(line, prefix); found {
			n, err := strconv.Atoi(value)
			if err != nil {
				t.Fatalf("series %q has value %q", prefix, value)
			}
			return n
		}
	}
	t.Fatalf("series %q is not exported", prefix)
	return 0
}

// TestRequestCounterIsLitAtZeroForEveryOperation is FR-007 and FR-008: an operation is on the
// dashboard with zeros before its first request.
func TestRequestCounterIsLitAtZeroForEveryOperation(t *testing.T) {
	metrics := NewMetrics()
	if len(requestOperations) != 6 {
		t.Fatalf("requestOperations = %v, want the 6 operations of the contract", requestOperations)
	}
	for _, operation := range requestOperations {
		for _, outcome := range cabberOutcomes {
			if got := requestSeries(t, metrics, operation, outcome); got != 0 {
				t.Errorf("%s/%s = %d at start, want 0", operation, outcome, got)
			}
		}
	}
}

// TestRequestCounterCountsEachRequestOnce is FR-003: one request to an operation adds one to one
// series — the outcome of the answer the client read — and to no other.
func TestRequestCounterCountsEachRequestOnce(t *testing.T) {
	metrics := NewMetrics()
	handler := NewRouter(func() bool { return true }, zerolog.Nop(), metrics, &stubOperations{}, nil)

	for _, tc := range []struct {
		method, path, body string
		operation, outcome string
	}{
		{http.MethodGet, pathHealth, "", operationHealthCheck, outcomeSuccess},
		{http.MethodGet, pathContract, "", operationGetContract, outcomeSuccess},
		{http.MethodPost, pathCabbers, `{"name":`, operationRegister, outcomeRejected},
		{http.MethodPost, pathCabberSession, `{"email":`, operationCreateSession, outcomeRejected},
		{http.MethodDelete, pathCabberSession, "", operationDeleteSession, outcomeUnauthorized},
		{http.MethodPost, pathCabberLocation, "", operationRecordLocation, outcomeUnauthorized},
	} {
		serveWith(handler, tc.method, tc.path, tc.body)
		for _, operation := range requestOperations {
			for _, outcome := range cabberOutcomes {
				want := 0
				if operation == tc.operation && outcome == tc.outcome {
					want = 1
				}
				if got := requestSeries(t, metrics, operation, outcome); got != want {
					t.Fatalf("after %s %s: %s/%s = %d, want %d", tc.method, tc.path, operation, outcome, got, want)
				}
			}
		}
		// Reset by rebuilding, so each case is read against zeros.
		metrics = NewMetrics()
		handler = NewRouter(func() bool { return true }, zerolog.Nop(), metrics, &stubOperations{}, nil)
	}
}

// TestHealthFailureIsAnUnavailableRequest keeps the 503 of a not-ready health-check an error of
// the operation.
func TestHealthFailureIsAnUnavailableRequest(t *testing.T) {
	metrics := NewMetrics()
	handler := NewRouter(func() bool { return false }, zerolog.Nop(), metrics, nil, nil)

	serveWith(handler, http.MethodGet, pathHealth, "")

	if got := requestSeries(t, metrics, operationHealthCheck, outcomeUnavailable); got != 1 {
		t.Fatalf("health_check/unavailable = %d, want 1", got)
	}
}

// TestRequestsNoOperationTookAreNotCounted is the edge case of the spec: a 404, a 405 and a HEAD of
// a GET-only path belong to no operation and add to no series.
func TestRequestsNoOperationTookAreNotCounted(t *testing.T) {
	metrics := NewMetrics()
	handler := NewRouter(func() bool { return true }, zerolog.Nop(), metrics, &stubOperations{}, nil)

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/unknown"},
		{http.MethodPost, pathHealth},
		{http.MethodHead, pathHealth},
		{http.MethodGet, pathCabbers},
		{http.MethodPut, pathCabberSession},
	} {
		serveWith(handler, tc.method, tc.path, "")
	}

	for _, operation := range requestOperations {
		for _, outcome := range cabberOutcomes {
			if got := requestSeries(t, metrics, operation, outcome); got != 0 {
				t.Errorf("%s/%s = %d, want 0", operation, outcome, got)
			}
		}
	}
	if strings.Count(scrape(t, metrics), "cabby_gateway_requests_total{") != len(requestOperations)*len(cabberOutcomes) {
		t.Error("the request counter grew a series no operation owns")
	}
}
