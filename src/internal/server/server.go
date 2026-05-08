// Package server implements the REST transport layer (handlers, routing,
// observability). It is a thin adapter over the engine facade and contains no
// domain or storage rules itself.
//
// References:
//   - spec/spec-005-rest-api.md           HTTP contract + status mapping
//   - spec/spec-001-mvp-basic-features.md error model
//   - spec/spec-004-observability-logging-and-metrics.md
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"jsondb/internal/engine"
)

// Header names used in the public contract.
const (
	HeaderRequestID = "X-Request-Id"
	HeaderETag      = "ETag"
	HeaderIfMatch   = "If-Match"
)

const (
	contentTypeJSON       = "application/json; charset=utf-8"
	contentTypeMergePatch = "application/merge-patch+json"
)

// Options configure the HTTP server.
type Options struct {
	Engine             *engine.Engine
	Logger             *slog.Logger
	MaxRequestBytes    int64 // default 1 MiB (spec-005)
	MaxResponseBytes   int64 // default 2 MiB (spec-005)
	MaxQueryBytes      int   // default 4096 (spec-005)
	SlowRequestMillis  int   // default 200 ms (spec-004)
	includeStackTraces bool  // for tests
}

// Handler is the http.Handler implementing /v1/...
type Handler struct {
	engine          *engine.Engine
	logger          *slog.Logger
	maxRequestBytes int64
	maxResponseSize int64
	maxQueryBytes   int
	slowMillis      int
	inflight        atomic.Int64
	reqTotals       *requestTotals
}

// requestTotals aggregates spec-004 request counters per operation.
type requestTotals struct {
	mu        sync.Mutex
	okByOp    map[string]int64
	errByOp   map[string]int64
	errCodes  map[string]int64
	conflicts int64
}

func newRequestTotals() *requestTotals {
	return &requestTotals{
		okByOp:   make(map[string]int64),
		errByOp:  make(map[string]int64),
		errCodes: make(map[string]int64),
	}
}

func (t *requestTotals) Record(op string, httpStatus int, errCode string) {
	if op == "" || op == "unknown" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if httpStatus < 400 {
		t.okByOp[op]++
		return
	}
	t.errByOp[op]++
	if errCode != "" {
		t.errCodes[errCode]++
	}
	if errCode == string(engine.CodeConflict) {
		t.conflicts++
	}
}

func (t *requestTotals) Snapshot() (buckets map[string]map[string]int64, conflicts int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return map[string]map[string]int64{
		"requests_ok_by_op":  cloneIntMap(t.okByOp),
		"requests_err_by_op": cloneIntMap(t.errByOp),
		"errors_total":       cloneIntMap(t.errCodes),
	}, t.conflicts
}

func cloneIntMap(m map[string]int64) map[string]int64 {
	o := make(map[string]int64, len(m))
	for k, v := range m {
		o[k] = v
	}
	return o
}

// New constructs the handler.
func New(opts Options) (*Handler, error) {
	if opts.Engine == nil {
		return nil, errors.New("server: Options.Engine is required")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	maxReq := opts.MaxRequestBytes
	if maxReq == 0 {
		maxReq = 1 << 20
	}
	maxResp := opts.MaxResponseBytes
	if maxResp == 0 {
		maxResp = 2 << 20
	}
	maxQuery := opts.MaxQueryBytes
	if maxQuery == 0 {
		maxQuery = 4096
	}
	slow := opts.SlowRequestMillis
	if slow == 0 {
		slow = 200
	}
	return &Handler{
		engine:          opts.Engine,
		logger:          logger,
		maxRequestBytes: maxReq,
		maxResponseSize: maxResp,
		maxQueryBytes:   maxQuery,
		slowMillis:      slow,
		reqTotals:       newRequestTotals(),
	}, nil
}

// Routes returns an http.Handler with the public endpoints mounted at /v1.
func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/metrics/snapshot", h.handleMetricsSnapshot)
	mux.HandleFunc("/v1/namespaces/", h.dispatch)
	return h.middleware(mux)
}

// ----------------------------------------------------------------------------
// Middleware
// ----------------------------------------------------------------------------

func (h *Handler) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Lightweight internal endpoint: avoid double-counting in requestTotals.
		if r.URL.Path == "/v1/metrics/snapshot" && r.Method == http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}

		reqID := newRequestID()
		ctx := context.WithValue(r.Context(), ctxKeyRequestID{}, reqID)
		w.Header().Set(HeaderRequestID, reqID)

		if r.URL != nil && len(r.URL.RawQuery) > h.maxQueryBytes {
			h.writeError(w, r, reqID, &engine.Error{
				Code: engine.CodeLimitExceeded, Message: "query string exceeds size limit",
				Details: map[string]any{"max_bytes": h.maxQueryBytes, "bytes": len(r.URL.RawQuery)},
			})
			h.logRequestEnd(r, reqID, "list", "", time.Now(), http.StatusRequestURITooLong, "LIMIT_EXCEEDED")
			return
		}

		started := time.Now()
		h.inflight.Add(1)
		defer h.inflight.Add(-1)

		op, target := classify(r)
		h.logger.Info("request.start", slog.String("event", "request.start"),
			slog.String("request_id", reqID), slog.String("op", op),
			slog.String("namespace", target.namespace), slog.String("path", target.path),
			slog.String("prefix", target.prefix))

		rw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r.WithContext(ctx))

		dur := time.Since(started)
		level := slog.LevelInfo
		errCode := ""
		status := "ok"
		if rw.status >= 400 {
			level = slog.LevelError
			status = "error"
			errCode = rw.errCode
		}
		if h.slowMillis > 0 && dur >= time.Duration(h.slowMillis)*time.Millisecond {
			if level == slog.LevelInfo {
				level = slog.LevelWarn
			}
		}
		h.logger.Log(r.Context(), level, "request.end",
			slog.String("event", "request.end"),
			slog.String("request_id", reqID),
			slog.String("op", op),
			slog.String("namespace", target.namespace),
			slog.String("path", target.path),
			slog.String("prefix", target.prefix),
			slog.String("status", status),
			slog.String("error_code", errCode),
			slog.Int("http_status", rw.status),
			slog.Int64("duration_ms", dur.Milliseconds()))

		h.reqTotals.Record(op, rw.status, errCode)
	})
}

func (h *Handler) handleMetricsSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set(HeaderRequestID, newRequestID())

	buckets, conflicts := h.reqTotals.Snapshot()
	em := h.engine.MetricsSnapshot()
	payload := map[string]any{
		"buckets":                   buckets,
		"conflicts_total":           conflicts,
		"cache_hits_total":          em.CacheHits,
		"cache_misses_total":        em.CacheMisses,
		"cache_invalidations_total": em.CacheInvalidations,
		"gauge_cache_entries":       em.CacheEntries,
		"gauge_cache_bytes":         em.CacheBytes,
		"gauge_inflight_requests":   h.inflight.Load(),
	}
	w.Header().Set("Content-Type", contentTypeJSON)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(payload)
}

type ctxKeyRequestID struct{}

func requestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyRequestID{}).(string); ok {
		return v
	}
	return ""
}

func newRequestID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

type statusRecorder struct {
	http.ResponseWriter
	status   int
	errCode  string
	wroteHdr bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.wroteHdr {
		return
	}
	s.wroteHdr = true
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wroteHdr {
		s.WriteHeader(http.StatusOK)
	}
	return s.ResponseWriter.Write(b)
}

type opTarget struct{ namespace, path, prefix string }

func classify(r *http.Request) (string, opTarget) {
	op := "unknown"
	t := opTarget{}
	if !strings.HasPrefix(r.URL.Path, "/v1/namespaces/") {
		return op, t
	}
	rest := strings.TrimPrefix(r.URL.Path, "/v1/namespaces/")
	idx := strings.IndexByte(rest, '/')
	if idx < 0 {
		t.namespace, _ = unescape(rest)
		return op, t
	}
	t.namespace, _ = unescape(rest[:idx])
	rest = rest[idx+1:]
	switch {
	case rest == "docs":
		op = "list"
		t.prefix = r.URL.Query().Get("prefix")
	case strings.HasPrefix(rest, "docs/"):
		t.path = rest[len("docs/"):]
		switch r.Method {
		case http.MethodPut:
			op = "put"
		case http.MethodGet:
			op = "get"
		case http.MethodPatch:
			op = "patch"
		case http.MethodDelete:
			op = "delete"
		}
	}
	return op, t
}

func (h *Handler) logRequestEnd(r *http.Request, reqID, op, _ string, started time.Time, httpStatus int, errCode string) {
	dur := time.Since(started)
	level := slog.LevelInfo
	if httpStatus >= 400 {
		level = slog.LevelError
	}
	h.logger.Log(r.Context(), level, "request.end",
		slog.String("event", "request.end"),
		slog.String("request_id", reqID),
		slog.String("op", op),
		slog.Int("http_status", httpStatus),
		slog.String("error_code", errCode),
		slog.Int64("duration_ms", dur.Milliseconds()))
}

// ----------------------------------------------------------------------------
// Dispatch
// ----------------------------------------------------------------------------

func (h *Handler) dispatch(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/v1/namespaces/")
	if rest == "" {
		h.writeError(w, r, requestIDFromContext(r.Context()),
			&engine.Error{Code: engine.CodeInvalidArgument, Message: "namespace missing"})
		return
	}
	idx := strings.IndexByte(rest, '/')
	if idx < 0 {
		h.writeError(w, r, requestIDFromContext(r.Context()),
			&engine.Error{Code: engine.CodeInvalidArgument, Message: "endpoint not found"})
		return
	}
	rawNS := rest[:idx]
	namespace, err := unescape(rawNS)
	if err != nil {
		h.writeError(w, r, requestIDFromContext(r.Context()),
			&engine.Error{Code: engine.CodeInvalidArgument, Message: "invalid namespace encoding",
				Details: map[string]any{"namespace": rawNS}})
		return
	}
	rest = rest[idx+1:]

	switch {
	case rest == "docs":
		if r.Method != http.MethodGet {
			h.methodNotAllowed(w, r)
			return
		}
		h.handleList(w, r, namespace)
	case strings.HasPrefix(rest, "docs/"):
		rawPath := rest[len("docs/"):]
		path, err := unescapePath(rawPath)
		if err != nil {
			h.writeError(w, r, requestIDFromContext(r.Context()),
				&engine.Error{Code: engine.CodeInvalidArgument, Message: "invalid path encoding",
					Details: map[string]any{"path": rawPath}})
			return
		}
		switch r.Method {
		case http.MethodGet:
			h.handleGet(w, r, namespace, path)
		case http.MethodPut:
			h.handlePut(w, r, namespace, path)
		case http.MethodPatch:
			h.handlePatch(w, r, namespace, path)
		case http.MethodDelete:
			h.handleDelete(w, r, namespace, path)
		default:
			h.methodNotAllowed(w, r)
		}
	default:
		h.writeError(w, r, requestIDFromContext(r.Context()),
			&engine.Error{Code: engine.CodeInvalidArgument, Message: "endpoint not found",
				Details: map[string]any{"path": rest}})
	}
}

func (h *Handler) methodNotAllowed(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	w.Header().Set("Allow", "GET, PUT, PATCH, DELETE")
	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(http.StatusMethodNotAllowed)
	body := map[string]any{"error": map[string]any{
		"code": "INVALID_ARGUMENT", "message": "method not allowed",
		"details": map[string]any{"request_id": reqID, "method": r.Method},
	}}
	_ = json.NewEncoder(w).Encode(body)
}

// ----------------------------------------------------------------------------
// Handlers
// ----------------------------------------------------------------------------

func (h *Handler) handleGet(w http.ResponseWriter, r *http.Request, namespace, path string) {
	reqID := requestIDFromContext(r.Context())
	pointers := r.URL.Query()["fields"]
	d, err := h.engine.Get(namespace, path, pointers)
	if err != nil {
		h.writeError(w, r, reqID, err)
		return
	}
	h.writeDocument(w, r, reqID, http.StatusOK, d)
}

func (h *Handler) handlePut(w http.ResponseWriter, r *http.Request, namespace, path string) {
	reqID := requestIDFromContext(r.Context())

	if err := validateRequestContentType(r, "application/json"); err != nil {
		h.writeError(w, r, reqID, err)
		return
	}

	body, err := h.readJSONBody(r)
	if err != nil {
		h.writeError(w, r, reqID, err)
		return
	}
	expectedRev, err := parseIfMatch(r.Header.Get(HeaderIfMatch))
	if err != nil {
		h.writeError(w, r, reqID, err)
		return
	}
	objBody, ok := body.(map[string]any)
	if !ok {
		h.writeError(w, r, reqID, &engine.Error{
			Code: engine.CodeInvalidArgument, Message: "request body must be a JSON object",
			Details: map[string]any{"namespace": namespace, "path": path},
		})
		return
	}
	res, err := h.engine.Put(namespace, path, objBody, expectedRev)
	if err != nil {
		h.writeError(w, r, reqID, err)
		return
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	h.writeDocument(w, r, reqID, status, res.Document)
}

func (h *Handler) handlePatch(w http.ResponseWriter, r *http.Request, namespace, path string) {
	reqID := requestIDFromContext(r.Context())

	if err := validateRequestContentType(r, "application/merge-patch+json"); err != nil {
		h.writeError(w, r, reqID, err)
		return
	}

	body, err := h.readJSONBody(r)
	if err != nil {
		h.writeError(w, r, reqID, err)
		return
	}
	expectedRev, err := parseIfMatch(r.Header.Get(HeaderIfMatch))
	if err != nil {
		h.writeError(w, r, reqID, err)
		return
	}
	d, err := h.engine.Patch(namespace, path, body, expectedRev)
	if err != nil {
		h.writeError(w, r, reqID, err)
		return
	}
	h.writeDocument(w, r, reqID, http.StatusOK, d)
}

func (h *Handler) handleDelete(w http.ResponseWriter, r *http.Request, namespace, path string) {
	reqID := requestIDFromContext(r.Context())
	expectedRev, err := parseIfMatch(r.Header.Get(HeaderIfMatch))
	if err != nil {
		h.writeError(w, r, reqID, err)
		return
	}
	if err := h.engine.Delete(namespace, path, expectedRev); err != nil {
		h.writeError(w, r, reqID, err)
		return
	}
	h.writeJSON(w, r, reqID, http.StatusOK, map[string]any{"deleted": true})
}

func (h *Handler) handleList(w http.ResponseWriter, r *http.Request, namespace string) {
	reqID := requestIDFromContext(r.Context())
	q := r.URL.Query()
	limit := 0
	if raw := q.Get("limit"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			h.writeError(w, r, reqID, &engine.Error{
				Code: engine.CodeInvalidArgument, Message: "invalid limit",
				Details: map[string]any{"limit": raw},
			})
			return
		}
		limit = v
	}
	prefix := q.Get("prefix")
	pointers := q["fields"]
	res, err := h.engine.List(namespace, prefix, limit, pointers)
	if err != nil {
		h.writeError(w, r, reqID, err)
		return
	}
	h.writeJSON(w, r, reqID, http.StatusOK, res)
}

// ----------------------------------------------------------------------------
// I/O helpers
// ----------------------------------------------------------------------------

func (h *Handler) readJSONBody(r *http.Request) (any, error) {
	defer func() { _ = r.Body.Close() }()
	if r.ContentLength > h.maxRequestBytes {
		return nil, &engine.Error{
			Code: engine.CodeLimitExceeded, Message: "request body exceeds size limit",
			Details: map[string]any{"max_bytes": h.maxRequestBytes, "bytes": r.ContentLength},
		}
	}
	limited := http.MaxBytesReader(nil, r.Body, h.maxRequestBytes)
	data, err := io.ReadAll(limited)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, &engine.Error{
				Code: engine.CodeLimitExceeded, Message: "request body exceeds size limit",
				Details: map[string]any{"max_bytes": h.maxRequestBytes},
			}
		}
		return nil, &engine.Error{
			Code: engine.CodeInvalidArgument, Message: "failed to read request body",
			Details: map[string]any{"error": err.Error()},
		}
	}
	if len(data) == 0 {
		return nil, &engine.Error{
			Code: engine.CodeInvalidArgument, Message: "request body must not be empty",
		}
	}
	var body any
	dec := json.NewDecoder(bytesReader(data))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		return nil, &engine.Error{
			Code: engine.CodeInvalidArgument, Message: "request body is not valid JSON",
			Details: map[string]any{"error": err.Error()},
		}
	}
	body = normalizeJSONNumbers(body)
	return body, nil
}

func (h *Handler) writeDocument(w http.ResponseWriter, r *http.Request, reqID string, status int, d engine.Document) {
	w.Header().Set("Content-Type", contentTypeJSON)
	if rev := d.Rev(); rev != "" {
		w.Header().Set(HeaderETag, fmt.Sprintf("%q", rev))
	}
	body, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		h.writeError(w, r, reqID, &engine.Error{
			Code: engine.CodeInternal, Message: "failed to marshal response",
			Details: map[string]any{"error": err.Error()},
		})
		return
	}
	if int64(len(body)) > h.maxResponseSize {
		h.writeError(w, r, reqID, &engine.Error{
			Code: engine.CodeLimitExceeded, Message: "response body exceeds size limit",
			Details: map[string]any{"max_bytes": h.maxResponseSize, "bytes": len(body)},
		})
		return
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (h *Handler) writeJSON(w http.ResponseWriter, _ *http.Request, _ string, status int, payload any) {
	body, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		http.Error(w, "marshal failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (h *Handler) writeError(w http.ResponseWriter, r *http.Request, reqID string, err error) {
	if reqID == "" {
		reqID = requestIDFromContext(r.Context())
		if reqID == "" {
			reqID = "unknown"
		}
	}
	engErr, ok := err.(*engine.Error)
	if !ok {
		engErr = &engine.Error{Code: engine.CodeInternal, Message: err.Error()}
	}
	if engErr.Details == nil {
		engErr.Details = map[string]any{}
	}
	engErr.Details["request_id"] = reqID

	status := httpStatusFor(engErr, r)
	if rec, ok := w.(*statusRecorder); ok {
		rec.errCode = string(engErr.Code)
	}
	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(status)
	body := map[string]any{"error": map[string]any{
		"code":    string(engErr.Code),
		"message": engErr.Message,
		"details": engErr.Details,
	}}
	_ = json.NewEncoder(w).Encode(body)
}

// httpStatusFor maps an engine error to the spec-005 status table.
//
// For CONFLICT we differentiate "If-Match supplied" -> 412 vs other conflicts
// -> 409 (currently unused but kept for symmetry).
func httpStatusFor(err *engine.Error, r *http.Request) int {
	switch err.Code {
	case engine.CodeNotFound:
		return http.StatusNotFound
	case engine.CodeConflict:
		if r != nil && r.Header.Get(HeaderIfMatch) != "" {
			return http.StatusPreconditionFailed
		}
		return http.StatusConflict
	case engine.CodeInvalidArgument:
		if violationsNonEmpty(err) {
			return http.StatusUnprocessableEntity
		}
		return http.StatusBadRequest
	case engine.CodeLimitExceeded:
		if msg := strings.ToLower(err.Message); strings.Contains(msg, "url") || strings.Contains(msg, "query") {
			return http.StatusRequestURITooLong
		}
		if msg := strings.ToLower(err.Message); strings.Contains(msg, "body") || strings.Contains(msg, "document") {
			return http.StatusRequestEntityTooLarge
		}
		return http.StatusRequestEntityTooLarge
	case engine.CodeInternal:
		return http.StatusInternalServerError
	}
	return http.StatusInternalServerError
}

func violationsNonEmpty(err *engine.Error) bool {
	if err == nil || err.Details == nil {
		return false
	}
	v, ok := err.Details["violations"]
	if !ok {
		return false
	}
	rv := reflect.ValueOf(v)
	return rv.Kind() == reflect.Slice && rv.Len() > 0
}

func parseIfMatch(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "*" {
		return "", &engine.Error{
			Code: engine.CodeInvalidArgument, Message: "If-Match: * is not supported",
		}
	}
	if !strings.HasPrefix(raw, `"`) || !strings.HasSuffix(raw, `"`) || len(raw) < 2 {
		return "", &engine.Error{
			Code: engine.CodeInvalidArgument, Message: "invalid If-Match: must be a quoted ETag",
			Details: map[string]any{"value": raw},
		}
	}
	return raw[1 : len(raw)-1], nil
}

func validateRequestContentType(r *http.Request, expectedMediaType string) *engine.Error {
	raw := strings.TrimSpace(r.Header.Get("Content-Type"))
	if raw == "" {
		return &engine.Error{
			Code:    engine.CodeInvalidArgument,
			Message: "missing Content-Type",
			Details: map[string]any{"expected": expectedMediaType},
		}
	}

	mt, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return &engine.Error{
			Code:    engine.CodeInvalidArgument,
			Message: "invalid Content-Type header",
			Details: map[string]any{"expected": expectedMediaType, "provided": raw, "error": err.Error()},
		}
	}

	if strings.ToLower(mt) != strings.ToLower(expectedMediaType) {
		return &engine.Error{
			Code:    engine.CodeInvalidArgument,
			Message: "invalid Content-Type media type",
			Details: map[string]any{"expected": expectedMediaType, "provided": mt, "provided_header": raw},
		}
	}

	return nil
}

// ----------------------------------------------------------------------------
// JSON helpers
// ----------------------------------------------------------------------------

// normalizeJSONNumbers walks a JSON value previously decoded with UseNumber()
// and converts json.Number to float64. The engine code paths rely on
// homogeneous float64 numerics for projection and patch comparisons.
func normalizeJSONNumbers(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			t[k] = normalizeJSONNumbers(val)
		}
		return t
	case []any:
		for i, val := range t {
			t[i] = normalizeJSONNumbers(val)
		}
		return t
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return f
		}
		return t.String()
	}
	return v
}

// bytesReader avoids importing bytes when only a single Reader is needed.
func bytesReader(b []byte) io.Reader { return &byteSliceReader{b: b} }

type byteSliceReader struct {
	b []byte
	i int
}

func (r *byteSliceReader) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

// unescape decodes a single percent-encoded URL path segment.
func unescape(s string) (string, error) {
	return urlPathUnescape(s)
}

func unescapePath(s string) (string, error) {
	parts := strings.Split(s, "/")
	for i, p := range parts {
		decoded, err := urlPathUnescape(p)
		if err != nil {
			return "", err
		}
		parts[i] = decoded
	}
	return strings.Join(parts, "/"), nil
}

// urlPathUnescape mirrors net/url.PathUnescape. We re-export for clarity and
// to keep the imports flat.
func urlPathUnescape(s string) (string, error) {
	if !strings.ContainsAny(s, "%+") {
		return s, nil
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '%':
			if i+2 >= len(s) {
				return "", fmt.Errorf("invalid percent encoding %q", s)
			}
			hi, err := unhex(s[i+1])
			if err != nil {
				return "", err
			}
			lo, err := unhex(s[i+2])
			if err != nil {
				return "", err
			}
			out = append(out, hi<<4|lo)
			i += 2
		default:
			out = append(out, s[i])
		}
	}
	return string(out), nil
}

func unhex(c byte) (byte, error) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', nil
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, nil
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, nil
	}
	return 0, fmt.Errorf("invalid hex byte %q", c)
}

// Compile-time check that we don't accidentally drop the merge-patch alias.
var _ = contentTypeMergePatch
