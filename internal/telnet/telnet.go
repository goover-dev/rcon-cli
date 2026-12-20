package telnet

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	defaultDialTimeout = 5 * time.Second
	defaultReadIdle    = 250 * time.Millisecond
	authPrompt         = "Please enter password:"
	authSuccess        = "Logon successful."
	authFailure        = "Password incorrect"
)

var (
	// ErrAuthFailed is returned when telnet authentication fails.
	ErrAuthFailed = errors.New("telnet: authentication failed")
	// ErrEmptyAddress is returned when address is empty.
	ErrEmptyAddress = errors.New("telnet: empty address")
)

// Option configures a telnet client.
type Option func(*Conn)

// SetDialTimeout sets the TCP dial timeout.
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

// Conn is a concurrency-safe Telnet RCON client (e.g. 7 Days to Die).
type Conn struct {
	mu          sync.Mutex
	conn        net.Conn
	dialTimeout time.Duration
	deadline    time.Duration
}

// Dial connects to a remote telnet server and authenticates if a password is provided.
func Dial(address, password string, opts ...Option) (*Conn, error) {
	return DialContext(context.Background(), address, password, opts...)
}

// DialContext connects to a remote telnet server using the provided context and authenticates.
func DialContext(ctx context.Context, address, password string, opts ...Option) (*Conn, error) {
	if address == "" {
		return nil, ErrEmptyAddress
	}

	c := &Conn{
		dialTimeout: defaultDialTimeout,
		deadline:    defaultDialTimeout,
	}
	for _, opt := range opts {
		opt(c)
	}

	dialer := net.Dialer{Timeout: c.dialTimeout}
	raw, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("telnet: dial: %w", err)
	}
	c.conn = raw

	if err := c.authenticate(password); err != nil {
		_ = c.Close()
		return nil, err
	}

	return c, nil
}

func (c *Conn) authenticate(password string) error {
	// Read initial banner/prompt briefly.
	banner, err := c.readUntilIdle(defaultReadIdle)
	if err != nil && !isTimeout(err) && !errors.Is(err, io.EOF) {
		return fmt.Errorf("telnet: read banner: %w", err)
	}

	if password == "" && !strings.Contains(banner, authPrompt) {
		return nil
	}

	if err := c.writeLine(password); err != nil {
		return fmt.Errorf("telnet: send password: %w", err)
	}

	resp, err := c.readUntilIdle(defaultReadIdle)
	if err != nil && !isTimeout(err) && !errors.Is(err, io.EOF) {
		return fmt.Errorf("telnet: auth response: %w", err)
	}

	if strings.Contains(resp, authFailure) {
		return ErrAuthFailed
	}

	// Drain any trailing post-login banner/MOTD lines (e.g. 7 Days to Die)
	// so they do not pollute the first Execute() response.
	if strings.Contains(resp, authSuccess) {
		_, _ = c.drainIdle(100 * time.Millisecond)
	}

	return nil
}

func (c *Conn) drainIdle(idle time.Duration) (string, error) {
	var buf bytes.Buffer
	tmp := make([]byte, 4096)
	for {
		if err := c.conn.SetReadDeadline(time.Now().Add(idle)); err != nil {
			return buf.String(), err
		}
		n, err := c.conn.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
		}
		if err != nil {
			if isTimeout(err) {
				return buf.String(), nil
			}
			return buf.String(), err
		}
	}
}

// Execute sends a single command line and returns the server's response.
func (c *Conn) Execute(command string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn == nil {
		return "", errors.New("telnet: connection is closed")
	}

	if err := c.writeLine(command); err != nil {
		return "", fmt.Errorf("telnet: write: %w", err)
	}

	resp, err := c.readUntilIdle(defaultReadIdle)
	if err != nil && !isTimeout(err) && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("telnet: read: %w", err)
	}

	return strings.TrimSpace(resp), nil
}

// Close closes the underlying TCP connection.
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

func (c *Conn) writeLine(line string) error {
	if err := c.conn.SetWriteDeadline(time.Now().Add(c.deadline)); err != nil {
		return err
	}
	_, err := io.WriteString(c.conn, line+"\r\n")
	return err
}

func (c *Conn) readUntilIdle(idle time.Duration) (string, error) {
	var buf bytes.Buffer
	tmp := make([]byte, 4096)

	// Wait up to c.deadline for the first byte, then idle duration for subsequent chunks.
	firstRead := true
	for {
		wait := idle
		if firstRead {
			wait = c.deadline
		}
		if err := c.conn.SetReadDeadline(time.Now().Add(wait)); err != nil {
			return buf.String(), err
		}

		n, err := c.conn.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
			firstRead = false
			// If we already got a clear auth result, return immediately without waiting.
			s := buf.String()
			if strings.Contains(s, authPrompt) || strings.Contains(s, authSuccess) || strings.Contains(s, authFailure) {
				return s, nil
			}
		}
		if err != nil {
			if isTimeout(err) && !firstRead {
				return buf.String(), nil
			}
			return buf.String(), err
		}
	}
}

// DialInteractive runs a simple interactive telnet session streaming between r/w and the server.
func DialInteractive(r io.Reader, w io.Writer, address, password string, opts ...Option) error {
	return DialInteractiveContext(context.Background(), r, w, address, password, opts...)
}

// DialInteractiveContext runs an interactive telnet session using the provided context.
func DialInteractiveContext(ctx context.Context, r io.Reader, w io.Writer, address, password string, opts ...Option) error {
	c, err := DialContext(ctx, address, password, opts...)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()

	scanner := bufio.NewScanner(r)
	const maxBuf = 1024 * 1024
	scanner.Buffer(make([]byte, 0, 64*1024), maxBuf)

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scanner.Text()
		if line == "" {
			continue
		}
		if line == ":q" || line == "exit" {
			break
		}
		resp, execErr := c.Execute(line)
		if resp != "" {
			_, _ = fmt.Fprintln(w, resp)
		}
		if execErr != nil {
			return execErr
		}
	}

	return scanner.Err()
}

func isTimeout(err error) bool {
	netErr, ok := errors.AsType[net.Error](err)
	return ok && netErr.Timeout()
}
