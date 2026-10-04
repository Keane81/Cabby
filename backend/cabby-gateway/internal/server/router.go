package server

import (
	"net/http"
	"strings"

	"github.com/Keane81/Cabby/backend/cabby-gateway/internal/authclient"
	"github.com/Keane81/Cabby/backend/cabby-gateway/internal/locationclient"
	"github.com/rs/zerolog"
)

const (
	pathHealth   = "/healthz"
	pathContract = "/openapi.yaml"
	// The cabber operations of the published contract: the account of a cabber and the sessions it
	// opens.
	pathCabbers        = "/cabbers"
	pathCabberSession  = "/cabber/session"
	pathCabberLocation = "/cabber/location"
)

// Router dispatches public-port requests to the operations of the published contract and rejects
// everything else with the unified error envelope. Every operation of the contract is counted
// in cabby_gateway_requests_total; a request no operation took (404, 405) is counted nowhere.
type Router struct {
	mux        *http.ServeMux
	ready      func() bool
	logger     zerolog.Logger
	observer   *Metrics
	operations authclient.Operations
	locations  locationclient.Locations
}

// NewRouter builds the public-port handler. observer may be nil when metrics
// are not collected; operations is the auth service the cabber operations run on and locations is
// the location service the record of a position goes to.
func NewRouter(
	ready func() bool,
	logger zerolog.Logger,
	observer *Metrics,
	operations authclient.Operations,
	locations locationclient.Locations,
) *Router {
	rt := &Router{
		mux: http.NewServeMux(), ready: ready, logger: logger, observer: observer,
		operations: operations, locations: locations,
	}

	// One line per operation of the contract: the mux owns the method check and the Allow header,
	// so a new operation is a new line here and nothing else.
	rt.route(http.MethodGet, pathHealth, operationHealthCheck, func(w http.ResponseWriter, _ *http.Request) {
		handleHealth(w, rt.ready, rt.logger, rt.observer)
	})
	rt.route(http.MethodGet, pathContract, operationGetContract, func(w http.ResponseWriter, _ *http.Request) {
		serveContract(w)
	})
	rt.route(http.MethodPost, pathCabbers, operationRegister, rt.counted(operationRegister, rt.registerCabber))
	rt.route(http.MethodPost, pathCabberSession, operationCreateSession, rt.counted(operationCreateSession, rt.createCabberSession))
	rt.route(http.MethodDelete, pathCabberSession, operationDeleteSession, rt.counted(operationDeleteSession, rt.deleteCabberSession))
	rt.route(http.MethodPost, pathCabberLocation, operationRecordLocation, rt.counted(operationRecordLocation, rt.recordCabberLocation))
	return rt
}

// route registers one operation of the contract and counts the answer it gives. The operation is a
// name from requestOperations, never a value of the request, so the counter keeps a fixed set of
// series.
func (rt *Router) route(method, path, operation string, handler http.HandlerFunc) {
	rt.mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		handler(recorder, r)
		if rt.observer != nil {
			rt.observer.observeRequest(operation, recorder.status)
		}
	})
}

// statusRecorder remembers the status written to the client; the first one stands, as it does for
// the connection.
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(status int) {
	if !s.wroteHeader {
		s.status, s.wroteHeader = status, true
	}
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Write(body []byte) (int, error) {
	s.wroteHeader = true
	return s.ResponseWriter.Write(body)
}

func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	probe := r
	if r.Method == http.MethodHead {
		// A GET pattern of the mux also takes HEAD, which the contract does not publish. A method no
		// route registers makes the mux answer as it does for any other unsupported one.
		probe = r.Clone(r.Context())
		probe.Method = http.MethodTrace
	}
	handler, pattern := rt.mux.Handler(probe)
	if pattern == "" {
		// The mux answers an unknown path or method in plain text; its answer is turned into the
		// envelope of the contract before it reaches the client.
		handler.ServeHTTP(&envelopeWriter{ResponseWriter: w}, r)
		return
	}
	handler.ServeHTTP(w, r)
}

// envelopeWriter rewrites the two plain-text failures of http.ServeMux — 404 and 405 — into the
// unified error envelope. The Allow header of a 405 is already set by the mux and stays.
type envelopeWriter struct {
	http.ResponseWriter
	rewritten bool
}

func (e *envelopeWriter) WriteHeader(status int) {
	switch status {
	case http.StatusNotFound:
		e.rewritten = true
		writeUnknownOperation(e.ResponseWriter)
	case http.StatusMethodNotAllowed:
		e.rewritten = true
		writeMethodNotAllowed(e.ResponseWriter, publishedMethods(e.Header().Get("Allow")))
	default:
		e.ResponseWriter.WriteHeader(status)
	}
}

func (e *envelopeWriter) Write(body []byte) (int, error) {
	if e.rewritten {
		return len(body), nil
	}
	return e.ResponseWriter.Write(body)
}

// publishedMethods drops the HEAD the mux adds next to every GET: the contract lists GET alone.
func publishedMethods(allow string) string {
	methods := strings.Split(allow, ", ")
	published := methods[:0]
	for _, method := range methods {
		if method != http.MethodHead {
			published = append(published, method)
		}
	}
	return strings.Join(published, ", ")
}
