package prusa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/icholy/digest"

	"github.com/JamieSinn/otel-prusa-link/internal/config"
)

// HTTPError is returned when the printer responds with a non-success status.
type HTTPError struct {
	Status int
	Path   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("prusa: GET %s: unexpected status %d", e.Path, e.Status)
}

// IsAuth reports whether err is an authentication failure (HTTP 401/403).
func IsAuth(err error) bool {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Status == http.StatusUnauthorized || he.Status == http.StatusForbidden
	}
	return false
}

type Client struct {
	base   string
	apiKey string
	hc     *http.Client
}

// New builds a Client. An API key, when set, is sent on every request via
// X-Api-Key; digest credentials, when set, engage only on a 401 challenge, so
// configuring both is harmless and maximizes firmware compatibility.
func New(cfg config.Config) *Client {
	var rt http.RoundTripper = http.DefaultTransport
	if cfg.DigestUser != "" && cfg.DigestPass != "" {
		rt = &digest.Transport{
			Username:  cfg.DigestUser,
			Password:  cfg.DigestPass,
			Transport: http.DefaultTransport,
		}
	}
	return &Client{
		base:   strings.TrimRight(cfg.PrinterBaseURL, "/"),
		apiKey: cfg.APIKey,
		hc:     &http.Client{Timeout: cfg.HTTPTimeout, Transport: rt},
	}
}

func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	_, err := c.get(ctx, "/api/v1/status", &s)
	return s, err
}

func (c *Client) Version(ctx context.Context) (Version, error) {
	var v Version
	_, err := c.get(ctx, "/api/version", &v)
	return v, err
}

func (c *Client) Info(ctx context.Context) (Info, error) {
	var i Info
	_, err := c.get(ctx, "/api/v1/info", &i)
	return i, err
}

// Job fetches the current print job. A 204 (no active job) returns (nil, nil).
func (c *Client) Job(ctx context.Context) (*JobStatus, error) {
	var j JobStatus
	noContent, err := c.get(ctx, "/api/v1/job", &j)
	if err != nil {
		return nil, err
	}
	if noContent {
		return nil, nil
	}
	return &j, nil
}

// get performs an authenticated GET and decodes the JSON body into out. It
// returns noContent=true when the printer replied 204 (out is left untouched).
func (c *Client) get(ctx context.Context, path string, out any) (noContent bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "application/json")
	if c.apiKey != "" {
		req.Header.Set("X-Api-Key", c.apiKey)
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return false, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	switch {
	case resp.StatusCode == http.StatusNoContent:
		return true, nil
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return false, fmt.Errorf("prusa: decode %s: %w", path, err)
		}
		return false, nil
	default:
		return false, &HTTPError{Status: resp.StatusCode, Path: path}
	}
}

var _ http.RoundTripper = (*digest.Transport)(nil)
