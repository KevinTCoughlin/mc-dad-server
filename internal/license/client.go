package license

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
)

const (
	defaultAPIURL  = "https://api.lemonsqueezy.com/v1/licenses"
	defaultTimeout = 10 * time.Second
)

// Client is a client for the LemonSqueezy License API.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// NewClient creates a new LemonSqueezy license client.
func NewClient() *Client {
	return &Client{
		baseURL: defaultAPIURL,
		httpClient: &http.Client{
			Timeout: defaultTimeout,
		},
	}
}

// Validate validates a license key with optional instance ID.
func (c *Client) Validate(ctx context.Context, licenseKey, instanceID string) (*ValidationResponse, error) {
	ctx, cancel := platform.WithTimeout(ctx, defaultTimeout)
	defer cancel()

	data := url.Values{}
	data.Set("license_key", licenseKey)
	if instanceID != "" {
		data.Set("instance_id", instanceID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/validate", bytes.NewBufferString(data.Encode()))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	var result ValidationResponse
	ok, err := c.do(req, &result)
	if err != nil {
		return nil, err
	}
	result.Valid = result.Valid && ok
	result.Error = snippet([]byte(result.Error))
	return &result, nil
}

// Activate activates a license key for a specific instance.
func (c *Client) Activate(ctx context.Context, licenseKey, instanceName string) (*ActivationResponse, error) {
	ctx, cancel := platform.WithTimeout(ctx, defaultTimeout)
	defer cancel()

	data := url.Values{}
	data.Set("license_key", licenseKey)
	data.Set("instance_name", instanceName)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/activate", bytes.NewBufferString(data.Encode()))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	var result ActivationResponse
	ok, err := c.do(req, &result)
	if err != nil {
		return nil, err
	}
	result.Activated = result.Activated && ok
	result.Error = snippet([]byte(result.Error))
	return &result, nil
}

// Deactivate deactivates a license key for a specific instance.
func (c *Client) Deactivate(ctx context.Context, licenseKey, instanceID string) (*DeactivationResponse, error) {
	ctx, cancel := platform.WithTimeout(ctx, defaultTimeout)
	defer cancel()

	data := url.Values{}
	data.Set("license_key", licenseKey)
	data.Set("instance_id", instanceID)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/deactivate", bytes.NewBufferString(data.Encode()))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	var result DeactivationResponse
	ok, err := c.do(req, &result)
	if err != nil {
		return nil, err
	}
	result.Deactivated = result.Deactivated && ok
	result.Error = snippet([]byte(result.Error))
	return &result, nil
}

// maxResponseSize caps a License API response body. A real one is under
// 2 KiB.
const maxResponseSize = 64 << 10

// do sends req and decodes the JSON body into result. ok is true for a 200.
//
// The License API answers a key it rejects with a 4xx status and a JSON
// body whose error field explains why: 404 "license_key not found.", 400
// "This license key has reached the activation limit.", 422 for a missing
// field. That is the API's answer, not a failure to reach it, so the body
// is decoded into result like a 200 (valid or activated is false, error is
// set). Only a transport error, a 429 or 5xx, or a body that is not that
// JSON is returned as an error, which callers may treat as "offline".
func (c *Client) do(req *http.Request, result any) (ok bool, err error) {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("sending request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return false, fmt.Errorf("reading response: %w", err)
	}
	if len(body) > maxResponseSize {
		return false, fmt.Errorf("status code %d: response larger than %d bytes", resp.StatusCode, maxResponseSize)
	}

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity:
		var answer struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &answer) != nil || answer.Error == "" {
			return false, fmt.Errorf("unexpected status code %d: %s", resp.StatusCode, snippet(body))
		}
	default:
		return false, fmt.Errorf("unexpected status code %d: %s", resp.StatusCode, snippet(body))
	}

	if err := json.Unmarshal(body, result); err != nil {
		return false, fmt.Errorf("parsing response: %w", err)
	}
	return resp.StatusCode == http.StatusOK, nil
}

// snippet returns the start of a response body or error field for a
// message, with control characters replaced so a hostile or broken proxy
// can't write escape sequences to the operator's terminal.
func snippet(body []byte) string {
	const maxLen = 200
	s := strings.ToValidUTF8(string(body), "\uFFFD")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if len(s) > maxLen {
		s = strings.ToValidUTF8(s[:maxLen], "") + "..."
	}
	return strings.TrimSpace(s)
}
