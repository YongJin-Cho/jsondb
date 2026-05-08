// Package client is the Client Core: a typed REST client that hides URL
// assembly, MIME negotiation, ETag/If-Match handling, and error parsing.
//
// References:
//   - spec/spec-005-rest-api.md
//   - arch/adr-018-process-module-layering-engine-server-client-ui.md
//
// CLI/MCP/UI layers should call through here instead of using net/http
// directly.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks to a jsondb-server.
type Client struct {
	baseURL *url.URL
	http    *http.Client
}

// Options configures the client.
type Options struct {
	BaseURL    string
	HTTPClient *http.Client
	Timeout    time.Duration // applied only when HTTPClient is nil
}

// New constructs a Client. BaseURL must point to the server origin (e.g.
// "http://127.0.0.1:8080"). The /v1 prefix is appended automatically.
func New(opts Options) (*Client, error) {
	if opts.BaseURL == "" {
		return nil, fmt.Errorf("client: BaseURL is required")
	}
	u, err := url.Parse(opts.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("client: invalid BaseURL: %w", err)
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: opts.Timeout}
		if opts.Timeout == 0 {
			hc.Timeout = 30 * time.Second
		}
	}
	return &Client{baseURL: u, http: hc}, nil
}

// Document is a freshly decoded JSON object.
type Document = map[string]any

// ListResult mirrors the server payload.
type ListResult struct {
	Items      []ListItem `json:"items"`
	Limit      int        `json:"limit"`
	NextCursor *string    `json:"next_cursor"`
}

// ListItem is a single entry in ListResult.Items.
type ListItem struct {
	ID        string         `json:"id"`
	Path      string         `json:"path"`
	Rev       string         `json:"rev"`
	UpdatedAt string         `json:"updated_at"`
	Fields    map[string]any `json:"fields,omitempty"`
}

// Error mirrors the wire shape and is returned for non-2xx responses.
type Error struct {
	HTTPStatus int            `json:"-"`
	Code       string         `json:"code"`
	Message    string         `json:"message"`
	Details    map[string]any `json:"details,omitempty"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("jsondb: %s (%d): %s", e.Code, e.HTTPStatus, e.Message)
}

// PutOptions controls Put.
type PutOptions struct {
	IfMatch string
}

// Put sends PUT and returns the stored document plus whether it was created.
func (c *Client) Put(ctx context.Context, namespace, path string, body Document, opts PutOptions) (Document, bool, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, false, err
	}
	req, err := c.newRequest(ctx, http.MethodPut, c.docURL(namespace, path), bytes.NewReader(raw))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if opts.IfMatch != "" {
		req.Header.Set("If-Match", strconv.Quote(opts.IfMatch))
	}
	doc, status, err := c.doDoc(req)
	if err != nil {
		return nil, false, err
	}
	return doc, status == http.StatusCreated, nil
}

// GetOptions controls Get.
type GetOptions struct {
	Fields []string
}

// Get retrieves the document, optionally projecting fields via JSON Pointer.
func (c *Client) Get(ctx context.Context, namespace, path string, opts GetOptions) (Document, error) {
	u := c.docURL(namespace, path)
	if len(opts.Fields) > 0 {
		q := u.Query()
		for _, f := range opts.Fields {
			q.Add("fields", f)
		}
		u.RawQuery = q.Encode()
	}
	req, err := c.newRequest(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	doc, _, err := c.doDoc(req)
	return doc, err
}

// PatchOptions controls Patch.
type PatchOptions struct {
	IfMatch string
}

// Patch applies a JSON Merge Patch.
func (c *Client) Patch(ctx context.Context, namespace, path string, patch any, opts PatchOptions) (Document, error) {
	raw, err := json.Marshal(patch)
	if err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodPatch, c.docURL(namespace, path), bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/merge-patch+json")
	if opts.IfMatch != "" {
		req.Header.Set("If-Match", strconv.Quote(opts.IfMatch))
	}
	doc, _, err := c.doDoc(req)
	return doc, err
}

// DeleteOptions controls Delete.
type DeleteOptions struct {
	IfMatch string
}

// Delete removes a document.
func (c *Client) Delete(ctx context.Context, namespace, path string, opts DeleteOptions) error {
	req, err := c.newRequest(ctx, http.MethodDelete, c.docURL(namespace, path), nil)
	if err != nil {
		return err
	}
	if opts.IfMatch != "" {
		req.Header.Set("If-Match", strconv.Quote(opts.IfMatch))
	}
	resp, body, err := c.do(req)
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return parseError(resp.StatusCode, body)
	}
	return nil
}

// ListOptions controls List.
type ListOptions struct {
	Prefix string
	Limit  int
	Fields []string
}

// List returns documents matching the prefix.
func (c *Client) List(ctx context.Context, namespace string, opts ListOptions) (*ListResult, error) {
	u := *c.baseURL
	u.Path = strings.TrimRight(u.Path, "/") + fmt.Sprintf("/v1/namespaces/%s/docs", url.PathEscape(namespace))
	q := u.Query()
	if opts.Prefix != "" {
		q.Set("prefix", opts.Prefix)
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	for _, f := range opts.Fields {
		q.Add("fields", f)
	}
	u.RawQuery = q.Encode()

	req, err := c.newRequest(ctx, http.MethodGet, &u, nil)
	if err != nil {
		return nil, err
	}
	resp, body, err := c.do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, parseError(resp.StatusCode, body)
	}
	var out ListResult
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("client: decode list response: %w", err)
	}
	return &out, nil
}

// ----------------------------------------------------------------------------
// Internal
// ----------------------------------------------------------------------------

func (c *Client) docURL(namespace, path string) *url.URL {
	u := *c.baseURL
	encodedPath := encodePath(path)
	u.Path = strings.TrimRight(u.Path, "/") + fmt.Sprintf("/v1/namespaces/%s/docs/%s", url.PathEscape(namespace), encodedPath)
	return &u
}

func (c *Client) newRequest(ctx context.Context, method string, u *url.URL, body io.Reader) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, method, u.String(), body)
}

func (c *Client) do(req *http.Request) (*http.Response, []byte, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp, nil, err
	}
	return resp, body, nil
}

func (c *Client) doDoc(req *http.Request) (Document, int, error) {
	resp, body, err := c.do(req)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, resp.StatusCode, parseError(resp.StatusCode, body)
	}
	doc := Document{}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &doc); err != nil {
			return nil, resp.StatusCode, fmt.Errorf("client: decode response: %w", err)
		}
	}
	return doc, resp.StatusCode, nil
}

func parseError(status int, body []byte) error {
	var wire struct {
		Error Error `json:"error"`
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &wire); err == nil && wire.Error.Code != "" {
			wire.Error.HTTPStatus = status
			return &wire.Error
		}
	}
	return &Error{HTTPStatus: status, Code: "INTERNAL", Message: strings.TrimSpace(string(body))}
}

func encodePath(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}
