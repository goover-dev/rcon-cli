package rcon

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	packetTypeResponseValue int32 = 0
	packetTypeExecCommand   int32 = 2
	packetTypeAuthResponse  int32 = 2
	packetTypeAuth          int32 = 3

	packetPaddingSize int32 = 2
	packetHeaderSize  int32 = 8 // ID (4) + Type (4)
	minPacketSize     int32 = packetHeaderSize + packetPaddingSize
	maxWritePacketLen int32 = 4096 + packetHeaderSize + packetPaddingSize
	maxReadPacketLen  int32 = 1024*1024 + packetHeaderSize + packetPaddingSize

	defaultDialTimeout   = 5 * time.Second
	defaultDeadline      = 5 * time.Second
	defaultMaxCommandLen = 1000
	multiPacketThreshold = 3900
	multiPacketIdle      = 150 * time.Millisecond
)

var (
	// ErrAuthFailed is returned when RCON authentication is rejected by the server.
	ErrAuthFailed = errors.New("rcon: authentication failed")
	// ErrCommandTooLong is returned when a command exceeds maxCommandLen bytes.
	ErrCommandTooLong = errors.New("rcon: command too long")
	// ErrCommandEmpty is returned when executing an empty command.
	ErrCommandEmpty = errors.New("rcon: command is empty")
	// ErrInvalidPacket is returned when a malformed packet is received.
	ErrInvalidPacket = errors.New("rcon: invalid packet")
	// ErrResponseMismatch is returned when response ID does not match request ID.
	ErrResponseMismatch = errors.New("rcon: response for another request")
)

// Option configures an RCON client.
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

// SetMaxCommandLen overrides the maximum allowed command length in bytes.
func SetMaxCommandLen(n int) Option {
	return func(c *Conn) {
		if n > 0 {
			c.maxCommandLen = n
		}
	}
}

// Conn is a concurrency-safe Source RCON client.
type Conn struct {
	mu            sync.Mutex
	conn          net.Conn
	dialTimeout   time.Duration
	deadline      time.Duration
	maxCommandLen int
	reqID         atomic.Int32
}

type packet struct {
	Size int32
	ID   int32
	Type int32
	Body string
}

// Dial connects to a Source RCON server and authenticates.
func Dial(address, password string, opts ...Option) (*Conn, error) {
	return DialContext(context.Background(), address, password, opts...)
}

// DialContext connects to a Source RCON server using the provided context and authenticates.
func DialContext(ctx context.Context, address, password string, opts ...Option) (*Conn, error) {
	c := &Conn{
		dialTimeout:   defaultDialTimeout,
		deadline:      defaultDeadline,
		maxCommandLen: defaultMaxCommandLen,
	}
	for _, opt := range opts {
		opt(c)
	}

	dialer := net.Dialer{Timeout: c.dialTimeout}
	raw, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("rcon: dial: %w", err)
	}
	c.conn = raw

	if err := c.auth(password); err != nil {
		_ = c.Close()
		return nil, err
	}

	return c, nil
}

func (c *Conn) nextID() int32 {
	id := c.reqID.Add(1)
	if id <= 0 {
		c.reqID.Store(1)
		return 1
	}
	return id
}

func (c *Conn) auth(password string) error {
	id := c.nextID()
	if err := c.writePacket(packet{
		ID:   id,
		Type: packetTypeAuth,
		Body: password,
	}); err != nil {
		return fmt.Errorf("rcon: auth write: %w", err)
	}

	resp, err := c.readPacket(c.deadline)
	if err != nil {
		return fmt.Errorf("rcon: auth read: %w", err)
	}

	// Some Source servers (e.g. CS:GO, ARK, Squad) send an empty
	// SERVERDATA_RESPONSE_VALUE before the actual SERVERDATA_AUTH_RESPONSE.
	if resp.Type == packetTypeResponseValue {
		resp, err = c.readPacket(c.deadline)
		if err != nil {
			return fmt.Errorf("rcon: auth read second packet: %w", err)
		}
	}

	if resp.Type != packetTypeAuthResponse {
		return fmt.Errorf("rcon: invalid authentication packet type %d", resp.Type)
	}

	if resp.ID == -1 || resp.ID != id {
		return ErrAuthFailed
	}

	return nil
}

// Execute sends a command and returns the (possibly multi-packet) response body.
func (c *Conn) Execute(command string) (string, error) {
	if command == "" {
		return "", ErrCommandEmpty
	}
	if len(command) > c.maxCommandLen {
		return "", ErrCommandTooLong
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn == nil {
		return "", errors.New("rcon: connection is closed")
	}

	id := c.nextID()
	if err := c.writePacket(packet{
		ID:   id,
		Type: packetTypeExecCommand,
		Body: command,
	}); err != nil {
		return "", fmt.Errorf("rcon: write: %w", err)
	}

	var first packet
	for {
		var err error
		first, err = c.readPacket(c.deadline)
		if err != nil {
			return "", fmt.Errorf("rcon: read: %w", err)
		}

		// Skip leading empty async packets (ID == 0) sent by some servers (e.g. Conan Exiles).
		if first.ID == 0 && first.Body == "" {
			continue
		}
		break
	}

	if first.ID != id && first.ID != 0 {
		return "", ErrResponseMismatch
	}

	var out strings.Builder
	out.WriteString(first.Body)

	// If the first packet is near the 4096-byte Source RCON chunk limit,
	// drain any continuation packets until an empty packet or brief idle timeout.
	if len(first.Body) >= multiPacketThreshold {
		for {
			next, readErr := c.readPacket(multiPacketIdle)
			if readErr != nil {
				if isTimeout(readErr) {
					break
				}
				return out.String(), fmt.Errorf("rcon: read continuation: %w", readErr)
			}
			if next.ID != id || next.Body == "" {
				break
			}
			out.WriteString(next.Body)
			if len(next.Body) < multiPacketThreshold {
				break
			}
		}
	}

	return out.String(), nil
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

func (c *Conn) writePacket(p packet) error {
	if err := c.conn.SetWriteDeadline(time.Now().Add(c.deadline)); err != nil {
		return err
	}

	bodyLen := len(p.Body)
	if bodyLen > int(maxWritePacketLen-minPacketSize) {
		return ErrCommandTooLong
	}

	//nolint:gosec // bodyLen is bounded above by maxWritePacketLen - minPacketSize (< 4096)
	size := packetHeaderSize + int32(bodyLen) + packetPaddingSize
	var buf bytes.Buffer
	buf.Grow(int(size) + 4)

	_ = binary.Write(&buf, binary.LittleEndian, size)
	_ = binary.Write(&buf, binary.LittleEndian, p.ID)
	_ = binary.Write(&buf, binary.LittleEndian, p.Type)
	buf.WriteString(p.Body)
	buf.Write([]byte{0x00, 0x00})

	_, err := c.conn.Write(buf.Bytes())
	return err
}

func (c *Conn) readPacket(timeout time.Duration) (packet, error) {
	if err := c.conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return packet{}, err
	}

	var size int32
	if err := binary.Read(c.conn, binary.LittleEndian, &size); err != nil {
		return packet{}, err
	}

	if size < minPacketSize || size > maxReadPacketLen {
		return packet{}, fmt.Errorf("%w: size %d out of bounds", ErrInvalidPacket, size)
	}

	payload := make([]byte, size)
	if _, err := io.ReadFull(c.conn, payload); err != nil {
		return packet{}, err
	}

	//nolint:gosec // payload length is guaranteed >= minPacketSize (10 bytes)
	id := int32(binary.LittleEndian.Uint32(payload[0:4]))
	//nolint:gosec // payload length is guaranteed >= minPacketSize (10 bytes)
	typ := int32(binary.LittleEndian.Uint32(payload[4:8]))
	body := strings.TrimRight(string(payload[8:size-packetPaddingSize]), "\x00")

	return packet{
		Size: size,
		ID:   id,
		Type: typ,
		Body: body,
	}, nil
}

func isTimeout(err error) bool {
	netErr, ok := errors.AsType[net.Error](err)
	return ok && netErr.Timeout()
}
