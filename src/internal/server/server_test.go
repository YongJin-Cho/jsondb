package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"jsondb/internal/client"
	"jsondb/internal/engine"
)

func newTestServer(t *testing.T) (*httptest.Server, *engine.Engine) {
	t.Helper()
	eng, err := engine.New(engine.Options{Root: t.TempDir(), FsyncDisabled: true})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	h, err := New(Options{Engine: eng, Logger: logger})
	if err != nil {
		t.Fatalf("server: %v", err)
	}
	srv := httptest.NewServer(h.Routes())
	t.Cleanup(srv.Close)
	return srv, eng
}

func TestRESTPutGetPatchDelete(t *testing.T) {
	srv, _ := newTestServer(t)
	c, err := client.New(client.Options{BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	ctx := context.Background()

	doc, created, err := c.Put(ctx, "default", "spec/foo", map[string]any{"title": "v1"}, client.PutOptions{})
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if !created {
		t.Fatalf("expected created=true")
	}
	if doc["rev"] != "1" {
		t.Fatalf("expected rev=1, got %v", doc["rev"])
	}

	got, err := c.Get(ctx, "default", "spec/foo", client.GetOptions{})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got["title"] != "v1" {
		t.Fatalf("title mismatch: %v", got)
	}

	patched, err := c.Patch(ctx, "default", "spec/foo", map[string]any{"status": "draft"}, client.PatchOptions{})
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if patched["status"] != "draft" {
		t.Fatalf("status not applied: %v", patched)
	}
	if patched["rev"] != "2" {
		t.Fatalf("expected rev=2 after patch, got %v", patched["rev"])
	}

	if err := c.Delete(ctx, "default", "spec/foo", client.DeleteOptions{}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	_, err = c.Get(ctx, "default", "spec/foo", client.GetOptions{})
	if err == nil {
		t.Fatalf("expected error after delete")
	}
	cerr, ok := err.(*client.Error)
	if !ok || cerr.Code != "NOT_FOUND" {
		t.Fatalf("expected NOT_FOUND, got %v", err)
	}
}

func TestRESTETagAndIfMatch(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := mustHTTP(t, http.MethodPut, srv.URL+"/v1/namespaces/default/docs/spec/x",
		map[string]string{"Content-Type": "application/json"},
		[]byte(`{"v":1}`))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}
	if etag := resp.Header.Get("ETag"); etag != `"1"` {
		t.Fatalf("expected ETag=\"1\", got %q", etag)
	}

	resp = mustHTTP(t, http.MethodPut, srv.URL+"/v1/namespaces/default/docs/spec/x",
		map[string]string{"Content-Type": "application/json", "If-Match": `"99"`},
		[]byte(`{"v":2}`))
	if resp.StatusCode != http.StatusPreconditionFailed {
		t.Fatalf("expected 412 for stale If-Match, got %d", resp.StatusCode)
	}

	resp = mustHTTP(t, http.MethodPut, srv.URL+"/v1/namespaces/default/docs/spec/x",
		map[string]string{"Content-Type": "application/json", "If-Match": `"1"`},
		[]byte(`{"v":2}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for matching If-Match, got %d", resp.StatusCode)
	}
}

func TestRESTContentTypeValidation(t *testing.T) {
	srv, _ := newTestServer(t)

	// Put: allow valid media type with charset parameter.
	resp := mustHTTP(t, http.MethodPut,
		srv.URL+"/v1/namespaces/default/docs/spec/ct/ok",
		map[string]string{"Content-Type": "application/json; charset=utf-8"},
		[]byte(`{"v":1}`))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for correct Put content-type, got %d: %s", resp.StatusCode, readBody(resp))
	}

	// Put: missing Content-Type.
	resp = mustHTTP(t, http.MethodPut,
		srv.URL+"/v1/namespaces/default/docs/spec/ct/missing",
		map[string]string{},
		[]byte(`{"v":1}`))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing Put content-type, got %d: %s", resp.StatusCode, readBody(resp))
	}
	if b := readBody(resp); !strings.Contains(b, "INVALID_ARGUMENT") {
		t.Fatalf("expected INVALID_ARGUMENT, got %s", b)
	}

	// Put: wrong Content-Type.
	resp = mustHTTP(t, http.MethodPut,
		srv.URL+"/v1/namespaces/default/docs/spec/ct/wrong-put",
		map[string]string{"Content-Type": "text/plain"},
		[]byte(`{"v":1}`))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for wrong Put content-type, got %d: %s", resp.StatusCode, readBody(resp))
	}

	// Patch: wrong Content-Type.
	resp = mustHTTP(t, http.MethodPatch,
		srv.URL+"/v1/namespaces/default/docs/spec/ct/ok",
		map[string]string{"Content-Type": "application/json"},
		[]byte(`{"status":"draft"}`))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for wrong Patch content-type, got %d: %s", resp.StatusCode, readBody(resp))
	}
}

// TestRESTXRequestIDOnContentTypeValidationErrors ensures spec-004 / spec-005:
// error responses include X-Request-Id and the same id in error.details (adr-021 paths).
func TestRESTXRequestIDOnContentTypeValidationErrors(t *testing.T) {
	srv, _ := newTestServer(t)

	resp := mustHTTP(t, http.MethodPut,
		srv.URL+"/v1/namespaces/default/docs/spec/rid/ct-miss",
		map[string]string{},
		[]byte(`{"v":1}`))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}
	assertErrorRequestIDMatchesHeader(t, resp)

	resp = mustHTTP(t, http.MethodPut,
		srv.URL+"/v1/namespaces/default/docs/spec/rid/ct-wrong",
		map[string]string{"Content-Type": "text/plain"},
		[]byte(`{"v":1}`))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}
	assertErrorRequestIDMatchesHeader(t, resp)

	mustHTTP(t, http.MethodPut, srv.URL+"/v1/namespaces/default/docs/spec/rid/patch-doc",
		map[string]string{"Content-Type": "application/json"},
		[]byte(`{"v":1}`))
	resp = mustHTTP(t, http.MethodPatch,
		srv.URL+"/v1/namespaces/default/docs/spec/rid/patch-doc",
		map[string]string{"Content-Type": "application/json"},
		[]byte(`{"x":1}`))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for wrong Patch content-type, got %d", resp.StatusCode)
	}
	assertErrorRequestIDMatchesHeader(t, resp)
}

func assertErrorRequestIDMatchesHeader(t *testing.T, resp *http.Response) {
	t.Helper()
	rid := resp.Header.Get(HeaderRequestID)
	if rid == "" {
		t.Fatalf("expected %s header", HeaderRequestID)
	}
	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var payload struct {
		Error struct {
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		t.Fatalf("json: %v body=%s", err, string(bodyBytes))
	}
	got, ok := payload.Error.Details["request_id"].(string)
	if !ok || got == "" {
		t.Fatalf("expected details.request_id string, got %#v", payload.Error.Details["request_id"])
	}
	if got != rid {
		t.Fatalf("details.request_id %q != header %q", got, rid)
	}
}

func TestRESTPutIfMatchMissingDocNotFound(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := mustHTTP(t, http.MethodPut, srv.URL+"/v1/namespaces/default/docs/spec/no-such-yet",
		map[string]string{"Content-Type": "application/json", "If-Match": `"1"`},
		[]byte(`{"v":1}`))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", resp.StatusCode, readBody(resp))
	}
	if b := readBody(resp); !strings.Contains(b, "NOT_FOUND") {
		t.Fatalf("NOT_FOUND: %s", b)
	}
}

func TestRESTMetricsSnapshot(t *testing.T) {
	srv, _ := newTestServer(t)
	mustHTTP(t, http.MethodPut, srv.URL+"/v1/namespaces/default/docs/spec/m1",
		map[string]string{"Content-Type": "application/json"},
		[]byte(`{"q":1}`))
	resp, err := http.Get(srv.URL + "/v1/metrics/snapshot")
	if err != nil {
		t.Fatalf("get metrics: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics: %d", resp.StatusCode)
	}
	var snap map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := snap["cache_hits_total"]; !ok {
		t.Fatalf("missing cache_hits_total in %v", snap)
	}
}

func TestRESTSchemaValidationHTTP422(t *testing.T) {
	srv, eng := newTestServer(t)
	const schemaID = "x://types/num-v1"
	if err := eng.Schemas().Register(schemaID, []byte(`{
		"type":"object",
		"required":["n"],
		"properties":{"n":{"type":"number"}}
	}`)); err != nil {
		t.Fatalf("register: %v", err)
	}
	resp := mustHTTP(t, http.MethodPut, srv.URL+"/v1/namespaces/default/docs/spec/typed-doc",
		map[string]string{"Content-Type": "application/json"},
		[]byte(`{"`+"$"+`schema":"`+schemaID+`","n":"not-a-number"}`))
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d: %s", resp.StatusCode, readBody(resp))
	}
}

func TestRESTPathNormalizationError(t *testing.T) {
	srv, _ := newTestServer(t)
	// %00 (NUL) is a path character we explicitly reject. It survives URL
	// parsing untouched (unlike "//" which is cleaned by the standard mux),
	// so it exercises the normalizer in the engine.
	resp := mustHTTP(t, http.MethodGet,
		srv.URL+"/v1/namespaces/default/docs/spec/bad%00thing", nil, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}
	body := readBody(resp)
	if !strings.Contains(body, "INVALID_ARGUMENT") {
		t.Fatalf("expected INVALID_ARGUMENT, got %s", body)
	}
}

func TestRESTRequestIDInLogsAndError(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := mustHTTP(t, http.MethodGet, srv.URL+"/v1/namespaces/default/docs/missing/doc", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", resp.StatusCode)
	}
	if rid := resp.Header.Get("X-Request-Id"); rid == "" {
		t.Fatalf("expected X-Request-Id header")
	}
	body := readBody(resp)
	if !strings.Contains(body, "request_id") {
		t.Fatalf("expected request_id in body, got %s", body)
	}
}

func TestRESTList(t *testing.T) {
	srv, _ := newTestServer(t)
	for i := 0; i < 3; i++ {
		mustHTTP(t, http.MethodPut, srv.URL+"/v1/namespaces/default/docs/spec/"+strconv.Itoa(i),
			map[string]string{"Content-Type": "application/json"},
			[]byte(`{"v":`+strconv.Itoa(i)+`}`))
	}
	resp := mustHTTP(t, http.MethodGet, srv.URL+"/v1/namespaces/default/docs?prefix=spec/", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var out struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(readBody(resp)), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(out.Items))
	}
}

func TestRESTBodyTooLarge(t *testing.T) {
	srv, _ := newTestServer(t)
	big := bytes.Repeat([]byte("x"), 2<<20)
	body := append([]byte(`{"v":"`), append(big, []byte(`"}`)...)...)
	resp := mustHTTP(t, http.MethodPut, srv.URL+"/v1/namespaces/default/docs/spec/big",
		map[string]string{"Content-Type": "application/json"}, body)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d", resp.StatusCode)
	}
}

func mustHTTP(t *testing.T, method, url string, headers map[string]string, body []byte) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func readBody(resp *http.Response) string {
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}
