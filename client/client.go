// Package client is the authenticated Broker SDK. It never reads the credential vault
// or constructs a campus Provider. A missing Broker is always an explicit error.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/link"
	"github.com/yingyx/sjtu-bridge/internal/local"
	"github.com/yingyx/sjtu-bridge/internal/servicecatalog"
)

type Client struct {
	mu    sync.RWMutex
	http  *http.Client
	token string
}

// Open uses passive IPC unless the caller has explicitly configured
// SJTU_BRIDGE_AUTOSTART_EXE with a trusted absolute sjtu executable.
func Open(path string) (*Client, error) {
	return OpenWithBroker(path, os.Getenv("SJTU_BRIDGE_AUTOSTART_EXE"))
}

// OpenWithBroker selects the optional launcher for this client only.
// An empty executable disables automatic startup even if the environment opts in.
func OpenWithBroker(path, executable string) (*Client, error) {
	return open(path, &local.Launcher{Executable: executable})
}

func open(path string, launcher *local.Launcher) (*Client, error) {
	endpoint, token, err := link.Load(path)
	if err != nil {
		var ce *link.ConnectionError
		if errors.As(err, &ce) {
			return nil, contracts.Fail(ce.Code, ce.Message)
		}
		return nil, contracts.Fail("CONNECTION_INVALID", "Invalid application connection")
	}
	return connectWithLauncher(endpoint, token, launcher), nil
}

// AttachSDK binds a one-use local data stream to this connection. The helper
// returns only a local address. Neither application nor vault secrets cross it.
func (c *Client) AttachSDK(ctx context.Context, proof []byte) (string, error) {
	var v struct {
		Endpoint string `json:"endpoint"`
	}
	err := c.call(ctx, "/v1/sdk/attach", map[string][]byte{"proof": proof}, &v)
	return v.Endpoint, err
}

func connect(endpoint, token string) *Client { return connectWithLauncher(endpoint, token, nil) }
func connectWithLauncher(endpoint, token string, launcher *local.Launcher) *Client {
	t := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return local.Connect(ctx, launcher, endpoint, local.Dial)
	}, MaxConnsPerHost: 2, MaxIdleConns: 2, IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 20 * time.Second, MaxResponseHeaderBytes: 8192}
	return &Client{http: &http.Client{Transport: t, Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, token: token}
}

// Close releases idle transports and prevents new requests. Cancel the
// request context separately to interrupt an in-flight operation.
func (c *Client) Close() {
	c.mu.Lock()
	c.token = ""
	c.mu.Unlock()
	c.http.CloseIdleConnections()
}
func (c *Client) request(ctx context.Context, path string, input any) (*http.Response, error) {
	method := "GET"
	var body []byte
	if input != nil {
		method = "POST"
		var e error
		body, e = json.Marshal(input)
		if e != nil || len(body) > contracts.MaxJSONBytes {
			return nil, contracts.Fail("INVALID_ARGUMENT", "Request exceeds 256 KiB")
		}
	}
	r, e := http.NewRequestWithContext(ctx, method, "http://bridge.local"+path, bytes.NewReader(body))
	if e != nil {
		return nil, contracts.Fail("INVALID_ARGUMENT", "Invalid request")
	}
	c.mu.RLock()
	token := c.token
	c.mu.RUnlock()
	if token == "" {
		return nil, contracts.Fail("SESSION_CLOSED", "Open a new Bridge session")
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	res, e := c.http.Do(r)
	if e != nil {
		return nil, transportError(ctx, e)
	}
	return res, nil
}

func transportError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return contracts.Fail("TIMEOUT", "Local request deadline exceeded")
	}
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return contracts.Fail("CANCELED", "Request canceled")
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return contracts.Fail("TIMEOUT", "Local request timed out")
	}
	if errors.Is(err, local.ErrStart) {
		return contracts.Fail("BROKER_START_FAILED", "Local Broker could not start")
	}
	if errors.Is(err, os.ErrPermission) {
		return contracts.Fail("BROKER_ACCESS_DENIED", "Local Broker transport access denied")
	}
	return contracts.Fail("BROKER_UNAVAILABLE", "Local Broker unreachable from this environment")
}

func responseError(raw []byte) error {
	var v struct {
		Error *contracts.Error `json:"error"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Error == nil || v.Error.Code == "" {
		return contracts.Fail("BROKER_UNAVAILABLE", "Invalid Broker error")
	}
	return v.Error
}

func (c *Client) call(ctx context.Context, path string, input, output any) error {
	res, e := c.request(ctx, path, input)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	limit := contracts.MaxJSONBytes
	if path == "/v1/capabilities" && input == nil && res.StatusCode == http.StatusOK {
		limit = contracts.MaxDiscoveryJSONBytes
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if e != nil {
		if ctx.Err() != nil {
			return transportError(ctx, e)
		}
		var timeout net.Error
		if errors.As(e, &timeout) && timeout.Timeout() {
			return transportError(ctx, e)
		}
		return contracts.Fail("RESPONSE_INCOMPLETE", "Broker response was interrupted")
	}
	if len(b) > limit {
		return contracts.Fail("RESPONSE_TOO_LARGE", "Oversized Broker response")
	}
	if res.StatusCode != http.StatusOK {
		return responseError(b)
	}
	if json.Unmarshal(b, output) != nil {
		return contracts.Fail("BROKER_UNAVAILABLE", "Invalid Broker response")
	}
	return nil
}
func (c *Client) Capabilities(ctx context.Context) ([]contracts.Capability, error) {
	var v []contracts.Capability
	e := c.call(ctx, "/v1/capabilities", nil, &v)
	return v, e
}

// Services always authenticates with the Broker before projecting available
// actions. A failed connection never falls back to the public task directory.
func (c *Client) Services(ctx context.Context, filter contracts.ServiceFilter) (contracts.ServicePage, error) {
	caps, err := c.Capabilities(ctx)
	if err != nil {
		return contracts.ServicePage{}, err
	}
	if ctx.Err() != nil {
		return contracts.ServicePage{}, transportError(ctx, ctx.Err())
	}
	return servicecatalog.Search(caps, filter)
}

func (c *Client) DescribeService(ctx context.Context, id string) (contracts.ServiceEntry, error) {
	caps, err := c.Capabilities(ctx)
	if err != nil {
		return contracts.ServiceEntry{}, err
	}
	if ctx.Err() != nil {
		return contracts.ServiceEntry{}, transportError(ctx, ctx.Err())
	}
	return servicecatalog.Describe(caps, id)
}

func (c *Client) Invoke(ctx context.Context, inv contracts.Invocation) (json.RawMessage, error) {
	var v json.RawMessage
	e := c.call(ctx, "/v1/invoke", inv, &v)
	return v, e
}
