package client

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cntechpower/anywhere/pkg/authsig"
)

// Options configures an Anywhere HTTP API client.
type Options struct {
	BaseURL        string
	KeyID          string
	PrivateKey     string
	PrivateKeyFile string
	Token          string
	Cookie         string
	CACertFile     string
	Insecure       bool
	Timeout        time.Duration
}

// APIError is returned when the server responds with a non-2xx HTTP status.
type APIError struct {
	StatusCode int    `json:"status_code"`
	Message    string `json:"message"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Message)
}

// Client talks to the Anywhere server HTTP management API.
type Client struct {
	baseURL string
	keyID   string
	privKey ed25519.PrivateKey
	token   string
	cookie  string
	http    *http.Client
}

// New constructs a Client from Options.
func New(opts Options) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("server URL is required")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "https://" + base
	}
	if _, err := url.ParseRequestURI(base); err != nil {
		return nil, fmt.Errorf("invalid server URL %q: %w", base, err)
	}

	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		//nolint:gosec // explicit opt-in for self-signed dev servers
		InsecureSkipVerify: opts.Insecure,
	}
	if opts.CACertFile != "" {
		pemBytes, err := os.ReadFile(opts.CACertFile)
		if err != nil {
			return nil, fmt.Errorf("read CA cert %q: %w", opts.CACertFile, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pemBytes) {
			return nil, fmt.Errorf("no valid PEM certificates in %q", opts.CACertFile)
		}
		tlsCfg.RootCAs = pool
	}

	var privKey ed25519.PrivateKey
	if strings.TrimSpace(opts.PrivateKey) != "" {
		var err error
		privKey, err = authsig.ParsePrivateKey(opts.PrivateKey)
		if err != nil {
			return nil, fmt.Errorf("parse private key: %w", err)
		}
	} else if strings.TrimSpace(opts.PrivateKeyFile) != "" {
		var err error
		privKey, err = authsig.LoadPrivateKeyFile(opts.PrivateKeyFile)
		if err != nil {
			return nil, err
		}
	}
	if len(privKey) > 0 && strings.TrimSpace(opts.KeyID) == "" {
		return nil, fmt.Errorf("key ID is required when using an Ed25519 private key")
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	return &Client{
		baseURL: base,
		keyID:   strings.TrimSpace(opts.KeyID),
		privKey: privKey,
		token:   strings.TrimSpace(opts.Token),
		cookie:  strings.TrimSpace(opts.Cookie),
		http: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				TLSClientConfig: tlsCfg,
			},
			// Never follow browser login redirects silently.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// Login authenticates with username, password, and optional TOTP code,
// returning the Set-Cookie header value to persist for subsequent calls.
func (c *Client) Login(ctx context.Context, username, password, otpCode string) (string, error) {
	form := url.Values{}
	form.Set("username", username)
	form.Set("password", password)
	if otpCode != "" {
		form.Set("otpcode", otpCode)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/user_login", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", parseAPIError(resp.StatusCode, body)
	}
	var cookies []string
	for _, ck := range resp.Cookies() {
		cookies = append(cookies, ck.Name+"="+ck.Value)
	}
	cookieHeader := strings.Join(cookies, "; ")
	if cookieHeader != "" {
		c.cookie = cookieHeader
	}
	return cookieHeader, nil
}

func (c *Client) WhoAmI(ctx context.Context) (*WhoAmI, error) {
	var out WhoAmI
	if err := c.getJSON(ctx, "/api/v1/whoami", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Summary(ctx context.Context) (*Summary, error) {
	var out Summary
	if err := c.getJSON(ctx, "/api/v1/summary", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListZones(ctx context.Context) ([]Zone, error) {
	var out []Zone
	if err := c.getJSON(ctx, "/api/v1/zone/list", &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) ListAgents(ctx context.Context) ([]Agent, error) {
	var out []Agent
	if err := c.getJSON(ctx, "/api/v1/agent/list", &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) ListProxies(ctx context.Context) ([]ProxyConfig, error) {
	var out []ProxyConfig
	if err := c.getJSON(ctx, "/api/v1/proxy/list", &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) AddProxy(ctx context.Context, r AddProxyRequest) (*ProxyConfig, error) {
	form := url.Values{}
	form.Set("user_name", r.UserName)
	form.Set("zone_name", r.ZoneName)
	form.Set("remote_port", strconv.Itoa(r.RemotePort))
	form.Set("local_addr", r.LocalAddr)
	form.Set("white_list_enable", strconv.FormatBool(r.WhiteListEnable))
	form.Set("white_list_ips", r.WhiteListIPs)
	listenType := r.ListenType
	if listenType == "" {
		listenType = "tcp"
	}
	form.Set("listen_type", listenType)
	if r.ListenIP != "" {
		form.Set("listen_ip", r.ListenIP)
	}
	if r.Remark != "" {
		form.Set("remark", r.Remark)
	}
	if r.PreferP2P {
		form.Set("prefer_p2p", "true")
	}
	if r.Compress {
		form.Set("compress", "true")
	}
	if r.BandwidthLimitKBps > 0 {
		form.Set("bandwidth_limit_kbps", strconv.Itoa(r.BandwidthLimitKBps))
	}

	var out ProxyConfig
	if err := c.postFormJSON(ctx, "/api/v1/proxy/add", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateProxy(ctx context.Context, r UpdateProxyRequest) (*ProxyConfig, error) {
	form := url.Values{}
	form.Set("user_name", r.UserName)
	form.Set("zone_name", r.ZoneName)
	form.Set("remote_port", strconv.Itoa(r.RemotePort))
	form.Set("local_addr", r.LocalAddr)
	form.Set("white_list_enable", strconv.FormatBool(r.WhiteListEnable))
	form.Set("white_list_ips", r.WhiteListIPs)
	if r.Remark != "" {
		form.Set("remark", r.Remark)
	}
	if r.PreferP2P != nil {
		form.Set("prefer_p2p", strconv.FormatBool(*r.PreferP2P))
	}
	if r.Compress != nil {
		form.Set("compress", strconv.FormatBool(*r.Compress))
	}
	if r.BandwidthLimitKBps != nil {
		form.Set("bandwidth_limit_kbps", strconv.Itoa(*r.BandwidthLimitKBps))
	}

	var out ProxyConfig
	if err := c.postFormJSON(ctx, "/api/v1/proxy/update", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ToggleProxy(ctx context.Context, id int64, enabled bool) (*ProxyConfig, error) {
	form := url.Values{}
	form.Set("id", strconv.FormatInt(id, 10))
	form.Set("enabled", strconv.FormatBool(enabled))

	var out ProxyConfig
	if err := c.postFormJSON(ctx, "/api/v1/proxy/toggle", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateProxyRemark(ctx context.Context, id int64, remark string) (*ProxyConfig, error) {
	form := url.Values{}
	form.Set("id", strconv.FormatInt(id, 10))
	form.Set("remark", remark)

	var out ProxyConfig
	if err := c.postFormJSON(ctx, "/api/v1/proxy/remark", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SetProxyPreferP2P(ctx context.Context, id int64, preferP2P bool) (*ProxyConfig, error) {
	form := url.Values{}
	form.Set("id", strconv.FormatInt(id, 10))
	form.Set("prefer_p2p", strconv.FormatBool(preferP2P))

	var out ProxyConfig
	if err := c.postFormJSON(ctx, "/api/v1/proxy/p2p", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) SetProxyCompress(ctx context.Context, id int64, compress bool) (*ProxyConfig, error) {
	form := url.Values{}
	form.Set("id", strconv.FormatInt(id, 10))
	form.Set("compress", strconv.FormatBool(compress))

	var out ProxyConfig
	if err := c.postFormJSON(ctx, "/api/v1/proxy/compress", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetProxyBandwidthLimit sets the per-rule TCP throughput cap in KiB/s (0 = unlimited).
func (c *Client) SetProxyBandwidthLimit(ctx context.Context, id int64, kbps int) (*ProxyConfig, error) {
	form := url.Values{}
	form.Set("id", strconv.FormatInt(id, 10))
	form.Set("bandwidth_limit_kbps", strconv.Itoa(kbps))

	var out ProxyConfig
	if err := c.postFormJSON(ctx, "/api/v1/proxy/ratelimit", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetProxyListenIP updates the server-side bind IP for a proxy rule (rebinds live if enabled).
func (c *Client) SetProxyListenIP(ctx context.Context, id int64, listenIP string) (*ProxyConfig, error) {
	form := url.Values{}
	form.Set("id", strconv.FormatInt(id, 10))
	form.Set("listen_ip", listenIP)

	var out ProxyConfig
	if err := c.postFormJSON(ctx, "/api/v1/proxy/listenip", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ProbeProxy checks backend TCP reachability via the zone's healthy agent.
func (c *Client) ProbeProxy(ctx context.Context, id int64) (*ProbeResult, error) {
	form := url.Values{}
	form.Set("id", strconv.FormatInt(id, 10))

	var out ProbeResult
	if err := c.postFormJSON(ctx, "/api/v1/proxy/probe", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GrantTempWhitelist temporarily allows an IP/CIDR on a proxy rule for ttlMinutes.
func (c *Client) GrantTempWhitelist(ctx context.Context, id int64, ip string, ttlMinutes int) (*TempWhitelistResponse, error) {
	form := url.Values{}
	form.Set("id", strconv.FormatInt(id, 10))
	if ip != "" {
		form.Set("ip", ip)
	}
	if ttlMinutes > 0 {
		form.Set("ttl_minutes", strconv.Itoa(ttlMinutes))
	}

	var out TempWhitelistResponse
	if err := c.postFormJSON(ctx, "/api/v1/proxy/whitelist/temp", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListAudit returns recent control-plane audit logs.
func (c *Client) ListAudit(ctx context.Context, limit int) ([]AuditLog, error) {
	path := "/api/v1/audit/list"
	if limit > 0 {
		path += "?limit=" + strconv.Itoa(limit)
	}
	var out []AuditLog
	if err := c.getJSON(ctx, path, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CheckPort checks whether a remote port is free (or suggests a free port when port == 0).
func (c *Client) CheckPort(ctx context.Context, port int, protocol, listenIP string) (*PortCheckResult, error) {
	q := url.Values{}
	if port > 0 {
		q.Set("port", strconv.Itoa(port))
	}
	if protocol != "" {
		q.Set("protocol", protocol)
	}
	if listenIP != "" {
		q.Set("listen_ip", listenIP)
	}
	path := "/api/v1/proxy/port/check"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out PortCheckResult
	if err := c.getJSON(ctx, path, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DialP2P requests a one-time P2P hole-punching token and ephemeral session key
// for the given proxy rule ID.
func (c *Client) DialP2P(ctx context.Context, id int64) (*P2PDialResponse, error) {
	form := url.Values{}
	form.Set("id", strconv.FormatInt(id, 10))

	var out P2PDialResponse
	if err := c.postFormJSON(ctx, "/api/v1/proxy/p2p/dial", form, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteProxy(ctx context.Context, id int64) error {
	form := url.Values{}
	form.Set("id", strconv.FormatInt(id, 10))
	return c.postFormJSON(ctx, "/api/v1/proxy/delete", form, nil)
}

func (c *Client) ListConns(ctx context.Context, userName, zoneName string) ([]ConnItem, error) {
	q := url.Values{}
	if userName != "" {
		q.Set("user_name", userName)
	}
	if zoneName != "" {
		q.Set("zone_name", zoneName)
	}
	path := "/api/v1/connection/list"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out []ConnItem
	if err := c.getJSON(ctx, path, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) KillConn(ctx context.Context, id int64) error {
	form := url.Values{}
	form.Set("id", strconv.FormatInt(id, 10))
	return c.postFormJSON(ctx, "/api/v1/connection/kill", form, nil)
}

func (c *Client) ListWhitelistDenys(ctx context.Context, limit int) ([]WhitelistDeny, error) {
	path := "/api/v1/whitelist/denys"
	if limit > 0 {
		path += "?limit=" + strconv.Itoa(limit)
	}
	var out []WhitelistDeny
	if err := c.getJSON(ctx, path, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) SupportIP(ctx context.Context) (string, error) {
	var out string
	if err := c.getJSON(ctx, "/api/v1/support/ip", &out); err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func (c *Client) getJSON(ctx context.Context, path string, dst interface{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	return c.doJSON(req, nil, dst)
}

func (c *Client) postFormJSON(ctx context.Context, path string, form url.Values, dst interface{}) error {
	body := []byte(form.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return c.doJSON(req, body, dst)
}

func (c *Client) doJSON(req *http.Request, body []byte, dst interface{}) error {
	req.Header.Set("Accept", "application/json")
	if c.keyID != "" && len(c.privKey) == ed25519.PrivateKeySize {
		if err := authsig.SignRequest(req, body, c.keyID, c.privKey); err != nil {
			return err
		}
	} else if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	} else if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusTemporaryRedirect {
		return &APIError{StatusCode: http.StatusUnauthorized, Message: "authentication required"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseAPIError(resp.StatusCode, respBody)
	}
	if dst == nil || len(respBody) == 0 {
		return nil
	}
	if err := json.Unmarshal(respBody, dst); err != nil {
		return fmt.Errorf("decode response from %s: %w", req.URL.Path, err)
	}
	return nil
}

func parseAPIError(status int, body []byte) *APIError {
	msg := strings.TrimSpace(string(body))
	var strMsg string
	if err := json.Unmarshal(body, &strMsg); err == nil && strMsg != "" {
		msg = strMsg
	} else {
		var obj map[string]interface{}
		if err := json.Unmarshal(body, &obj); err == nil {
			if d, ok := obj["data"].(string); ok && d != "" {
				msg = d
			} else if m, ok := obj["message"].(string); ok && m != "" {
				msg = m
			}
		}
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	return &APIError{StatusCode: status, Message: msg}
}
