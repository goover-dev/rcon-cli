package webrcon

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const (
	defaultDialTimeout = 5 * time.Second
	defaultDeadline    = 5 * time.Second
	defaultSenderName  = "rcon-cli"
)

var (
	// ErrAuthFailed is returned when WebRCON connection or authentication fails.
	ErrAuthFailed = errors.New("webrcon: authentication failed")
	// ErrEmptyAddress is returned when address is empty.
	ErrEmptyAddress = errors.New("webrcon: empty address")
)

// Option configures a WebRCON client.
type Option func(*Conn)

// SetDialTimeout sets the WebSocket handshake timeout.
func SetDialTimeout(timeout time.Duration) Option {
	return func(c *Conn) {
		if timeout > 0 {
			c.dialTimeout = timeout
		}
	}
}

// SetDeadline sets the per-command read/write deadline.
func SetDeadline(timeout time.Duration) Option {
	return func(c *Conn) {
		if timeout > 0 {
			c.deadline = timeout
		}
	}
}

type request struct {
	Identifier int32  `json:"Identifier"`
	Message    string `json:"Message"`
	Name       string `json:"Name"`
}

type response struct {
	Message    string `json:"Message"`
	Identifier int32  `json:"Identifier"`
	Type       string `json:"Type"`
	Stacktrace string `json:"Stacktrace"`
}

// Conn is a concurrency-safe Rust WebRCON client.
type Conn struct {
	mu          sync.Mutex
	conn        *websocket.Conn
	dialTimeout time.Duration
	deadline    time.Duration
	reqID       atomic.Int32
}

// Dial connects to a Rust WebRCON endpoint using a properly escaped password path.
func Dial(address, password string, opts ...Option) (*Conn, error) {
	return DialContext(context.Background(), address, password, opts...)
}

// DialContext connects to a Rust WebRCON endpoint using the provided context and escaped password path.
func DialContext(ctx context.Context, address, password string, opts ...Option) (*Conn, error) {
	if address == "" {
		return nil, ErrEmptyAddress
	}

	c := &Conn{
		dialTimeout: defaultDialTimeout,
		deadline:    defaultDeadline,
	}
	for _, opt := range opts {
		opt(c)
	}

	// Escape password so special characters (#, %, ?, /, &) do not break the URL.
	endpoint := (&url.URL{
		Scheme:  "ws",
		Host:    address,
		Path:    "/" + password,
		RawPath: "/" + url.PathEscape(password),
	}).String()

	dialer := websocket.Dialer{
		HandshakeTimeout: c.dialTimeout,
	}

	wsConn, httpResp, err := dialer.DialContext(ctx, endpoint, nil)
	if httpResp != nil && httpResp.Body != nil {
		_ = httpResp.Body.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAuthFailed, err)
	}

	c.conn = wsConn
	return c, nil
}

// Execute sends a command over WebRCON and waits for the matching response identifier.
func (c *Conn) Execute(command string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn == nil {
		return "", errors.New("webrcon: connection is closed")
	}

	id := c.reqID.Add(1)
	if id <= 0 {
		c.reqID.Store(1)
		id = 1
	}

	if err := c.conn.SetWriteDeadline(time.Now().Add(c.deadline)); err != nil {
		return "", fmt.Errorf("webrcon: set write deadline: %w", err)
	}

	if err := c.conn.WriteJSON(request{
		Identifier: id,
		Message:    command,
		Name:       defaultSenderName,
	}); err != nil {
		return "", fmt.Errorf("webrcon: write: %w", err)
	}

	if err := c.conn.SetReadDeadline(time.Now().Add(c.deadline)); err != nil {
		return "", fmt.Errorf("webrcon: set read deadline: %w", err)
	}

	for {
		var resp response
		if err := c.conn.ReadJSON(&resp); err != nil {
			return "", fmt.Errorf("webrcon: read: %w", err)
		}

		// Ignore asynchronous server log broadcasts (Identifier == 0 or -1) until our reply arrives.
		if resp.Identifier == id {
			return resp.Message, nil
		}
	}
}

// Close cleanly closes the WebSocket connection.
func (c *Conn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn == nil {
		return nil
	}

	err := c.conn.Close()
	c.conn = nil
	return err
}
