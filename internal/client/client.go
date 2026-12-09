// Package client is a minimal HTTP client for the Phoenix Alerts Management API.
// Field sources are recorded in docs/api-notes.md (M measured, D documented, U unverified).
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

const DefaultBaseURL = "https://api.phoenixalerts.com/v1"

type Client struct {
	baseURL   string
	apiKey    string
	userAgent string
	http      *http.Client
}

func New(baseURL, apiKey, userAgent string) *Client {
	return &Client{
		baseURL:   strings.TrimRight(baseURL, "/"),
		apiKey:    apiKey,
		userAgent: userAgent,
		http:      &http.Client{Timeout: 60 * time.Second},
	}
}

// Error is the API error envelope {"error":{type,code,message,request_id,fields}} (M, D).
type Error struct {
	Status    int          `json:"-"`
	Type      string       `json:"type"`
	Code      string       `json:"code"`
	Message   string       `json:"message"`
	RequestID string       `json:"request_id"`
	Fields    []FieldError `json:"fields"`
}

type FieldError struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Phoenix Alerts API returned HTTP %d", e.Status)
	if e.Code != "" {
		fmt.Fprintf(&b, " %s", e.Code)
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	for _, f := range e.Fields {
		fmt.Fprintf(&b, "\n  %s: %s", f.Path, f.Message)
	}
	if e.RequestID != "" {
		fmt.Fprintf(&b, "\n(request_id %s)", e.RequestID)
	}
	return b.String()
}

// ErrorCode returns the API error code and HTTP status of err, or "" and 0.
func ErrorCode(err error) (string, int) {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr.Code, apiErr.Status
	}
	return "", 0
}

func IsNotFound(err error) bool {
	_, status := ErrorCode(err)
	return status == http.StatusNotFound
}

// Do sends body as JSON (when non-nil), decodes a 2xx response into out (when non-nil)
// and returns the HTTP status. Non-2xx responses return *Error.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, err
	}
	// Never log headers: they carry the key.
	tflog.Debug(ctx, "Phoenix Alerts API call", map[string]any{
		"method": method, "path": path, "status": resp.StatusCode, "request_id": resp.Header.Get("x-request-id"),
	})

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var env struct {
			Error *Error `json:"error"`
		}
		apiErr := &Error{}
		if json.Unmarshal(data, &env) == nil && env.Error != nil {
			apiErr = env.Error
		} else {
			apiErr.Message = strings.TrimSpace(string(data))
		}
		apiErr.Status = resp.StatusCode
		if apiErr.RequestID == "" {
			apiErr.RequestID = resp.Header.Get("x-request-id")
		}
		return resp.StatusCode, apiErr
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.StatusCode, fmt.Errorf("decoding %s %s response: %w", method, path, err)
		}
	}
	return resp.StatusCode, nil
}

// ListAll follows cursor pagination: {"object":"list","data":[...],"next_cursor","has_more"} (M).
func ListAll[T any](ctx context.Context, c *Client, path string, query url.Values) ([]T, error) {
	if query == nil {
		query = url.Values{}
	}
	var all []T
	for {
		var page struct {
			Data       []T     `json:"data"`
			NextCursor *string `json:"next_cursor"`
			HasMore    bool    `json:"has_more"`
		}
		p := path
		if len(query) > 0 {
			p += "?" + query.Encode()
		}
		if _, err := c.Do(ctx, http.MethodGet, p, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Data...)
		if !page.HasMore || page.NextCursor == nil || *page.NextCursor == "" {
			return all, nil
		}
		query.Set("cursor", *page.NextCursor)
	}
}
