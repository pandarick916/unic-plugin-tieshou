// Package gateway is the plugin's HTTP client for the Tieshou AI service.
// It stores one anonymous device token and never stores or logs clipboard text.
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Kind int

const (
	KindOther Kind = iota
	KindUnauthorized
	KindQuotaExhausted
	KindRateLimited
	KindTextTooLong
	KindServiceUnavailable
)

type Error struct {
	Kind   Kind
	Status int
}

func (e *Error) Error() string {
	switch e.Kind {
	case KindUnauthorized:
		return "gateway: unauthorized"
	case KindQuotaExhausted:
		return "gateway: quota exhausted"
	case KindRateLimited:
		return "gateway: rate limited"
	case KindTextTooLong:
		return "gateway: text too long"
	case KindServiceUnavailable:
		return "gateway: service unavailable"
	default:
		return "gateway: request failed"
	}
}

func KindOf(err error) Kind {
	var target *Error
	if errors.As(err, &target) {
		return target.Kind
	}
	return KindOther
}

const (
	stateFilename = "tieshou-state.json"
	tokenPrefix   = "ts_dev_"
)

type Client struct {
	baseURL        string
	license        string
	statePath      string
	httpClient     *http.Client
	runMu          sync.Mutex
	token          string
	stateLoaded    bool
	licenseChecked bool
}

func New(baseURL, license, stateDir string) (*Client, error) {
	raw := strings.TrimSpace(baseURL)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("invalid gateway URL")
	}
	if stateDir == "" {
		stateDir = "."
	}
	return &Client{
		baseURL:    strings.TrimRight(raw, "/"),
		license:    strings.TrimSpace(license),
		statePath:  filepath.Join(stateDir, stateFilename),
		httpClient: &http.Client{Timeout: 85 * time.Second},
	}, nil
}

// Run performs one action. It bootstraps an anonymous token on first use,
// optionally activates a configured license, and gives one retry when the
// stored token was invalidated.
func (c *Client) Run(ctx context.Context, action, text string) (string, error) {
	c.runMu.Lock()
	defer c.runMu.Unlock()

	token, err := c.ensureToken(ctx)
	if err != nil {
		return "", err
	}
	c.ensureLicense(ctx, token)
	out, err := c.callAction(ctx, token, action, text)
	if KindOf(err) != KindUnauthorized {
		return out, err
	}

	c.token = ""
	c.licenseChecked = false
	token, err = c.ensureToken(ctx)
	if err != nil {
		return "", err
	}
	c.ensureLicense(ctx, token)
	return c.callAction(ctx, token, action, text)
}

func (c *Client) ensureToken(ctx context.Context) (string, error) {
	if !c.stateLoaded {
		c.loadState()
		c.stateLoaded = true
	}
	if c.token != "" {
		return c.token, nil
	}
	token, err := c.bootstrap(ctx)
	if err != nil {
		return "", err
	}
	c.token = token
	c.saveState()
	return token, nil
}

func (c *Client) ensureLicense(ctx context.Context, token string) {
	if c.license == "" || c.licenseChecked {
		return
	}
	status, _, err := c.postJSON(ctx, "/v1/license/redeem", token, map[string]string{"code": c.license})
	if err != nil {
		// Network/5xx failures retry on the next action. A newer device token
		// also resets this flag so the code is bound to the new device.
		return
	}
	if status >= 200 && status < 300 {
		c.licenseChecked = true
		return
	}
	if status >= 400 && status < 500 && status != http.StatusUnauthorized {
		// Permanent rejection (bad code, expired, device limit): keep the
		// free tier instead of retrying on every action.
		c.licenseChecked = true
	}
}

func (c *Client) callAction(ctx context.Context, token, action, text string) (string, error) {
	status, body, err := c.postJSON(ctx, "/v1/action", token, map[string]string{
		"action": action,
		"text":   text,
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		return "", &Error{Kind: KindServiceUnavailable}
	}
	if status < 200 || status >= 300 {
		return "", &Error{Kind: statusKind(status), Status: status}
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(body, &out); err != nil || strings.TrimSpace(out.Text) == "" {
		return "", &Error{Kind: KindServiceUnavailable}
	}
	return out.Text, nil
}

func (c *Client) bootstrap(ctx context.Context) (string, error) {
	status, body, err := c.postJSON(ctx, "/v1/bootstrap", "", nil)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		return "", &Error{Kind: KindServiceUnavailable}
	}
	if status < 200 || status >= 300 {
		return "", &Error{Kind: statusKind(status), Status: status}
	}
	var out struct {
		DeviceToken string `json:"device_token"`
	}
	if err := json.Unmarshal(body, &out); err != nil || !strings.HasPrefix(out.DeviceToken, tokenPrefix) {
		return "", &Error{Kind: KindServiceUnavailable}
	}
	return out.DeviceToken, nil
}

func (c *Client) postJSON(ctx context.Context, path, token string, payload any) (int, []byte, error) {
	var reader io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, reader)
	if err != nil {
		return 0, nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, body, nil
}

func (c *Client) loadState() {
	data, err := os.ReadFile(c.statePath)
	if err != nil {
		return
	}
	var state struct {
		DeviceToken string `json:"device_token"`
	}
	if json.Unmarshal(data, &state) != nil {
		return
	}
	if strings.HasPrefix(state.DeviceToken, tokenPrefix) {
		c.token = state.DeviceToken
	}
}

func (c *Client) saveState() {
	if c.token == "" {
		return
	}
	data, err := json.Marshal(struct {
		DeviceToken string `json:"device_token"`
	}{DeviceToken: c.token})
	if err != nil {
		return
	}
	_ = os.WriteFile(c.statePath, data, 0o600)
}

func statusKind(status int) Kind {
	switch status {
	case http.StatusUnauthorized:
		return KindUnauthorized
	case http.StatusPaymentRequired:
		return KindQuotaExhausted
	case http.StatusRequestEntityTooLarge:
		return KindTextTooLong
	case http.StatusTooManyRequests:
		return KindRateLimited
	default:
		if status >= 500 {
			return KindServiceUnavailable
		}
		return KindOther
	}
}
