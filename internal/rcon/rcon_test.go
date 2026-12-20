package rcon_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/goover-dev/rcon-cli/internal/rcon"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeMockPacket(w io.Writer, id, typ int32, body string) error {
	size := int32(8 + len(body) + 2)
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, size)
	_ = binary.Write(&buf, binary.LittleEndian, id)
	_ = binary.Write(&buf, binary.LittleEndian, typ)
	buf.WriteString(body)
	buf.Write([]byte{0x00, 0x00})
	_, err := w.Write(buf.Bytes())
	return err
}

func readMockPacket(r io.Reader) (int32, int32, string, error) {
	var size int32
	if err := binary.Read(r, binary.LittleEndian, &size); err != nil {
		return 0, 0, "", err
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, 0, "", err
	}
	id := int32(binary.LittleEndian.Uint32(payload[0:4]))
	typ := int32(binary.LittleEndian.Uint32(payload[4:8]))
	body := strings.TrimRight(string(payload[8:size-2]), "\x00")
	return id, typ, body, nil
}

func startMockRCONServer(t *testing.T, password string, doubleAuth bool, handler func(cmd string) []string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				for {
					id, typ, body, err := readMockPacket(c)
					if err != nil {
						return
					}
					switch typ {
					case 3: // AUTH
						if doubleAuth {
							_ = writeMockPacket(c, id, 0, "")
						}
						if body == password {
							_ = writeMockPacket(c, id, 2, "")
						} else {
							_ = writeMockPacket(c, -1, 2, "")
						}
					case 2: // EXEC
						chunks := handler(body)
						for _, ch := range chunks {
							_ = writeMockPacket(c, id, 0, ch)
						}
					}
				}
			}(conn)
		}
	}()

	return ln.Addr().String()
}

func TestDialAuthAndDoubleAuthPacket(t *testing.T) {
	addr := startMockRCONServer(t, "secret", true, func(cmd string) []string {
		return []string{"ECHO: " + cmd}
	})

	client, err := rcon.Dial(addr, "secret", rcon.SetDialTimeout(2*time.Second), rcon.SetDeadline(2*time.Second))
	require.NoError(t, err)
	defer client.Close()

	resp, err := client.Execute("status")
	require.NoError(t, err)
	assert.Equal(t, "ECHO: status", resp)
}

func TestDialWrongPassword(t *testing.T) {
	addr := startMockRCONServer(t, "secret", false, nil)

	_, err := rcon.Dial(addr, "wrong", rcon.SetDialTimeout(2*time.Second), rcon.SetDeadline(2*time.Second))
	assert.ErrorIs(t, err, rcon.ErrAuthFailed)
}

func TestExecuteMultiPacketResponse(t *testing.T) {
	chunk1 := strings.Repeat("A", 4000)
	chunk2 := strings.Repeat("B", 1200)
	addr := startMockRCONServer(t, "secret", false, func(_ string) []string {
		return []string{chunk1, chunk2}
	})

	client, err := rcon.Dial(addr, "secret", rcon.SetDialTimeout(2*time.Second), rcon.SetDeadline(2*time.Second))
	require.NoError(t, err)
	defer client.Close()

	resp, err := client.Execute("find sv")
	require.NoError(t, err)
	assert.Equal(t, chunk1+chunk2, resp)
}

func TestExecuteOversizedSinglePacket(t *testing.T) {
	// Factorio / Minecraft / ARK can return >4096 bytes in a single RCON packet.
	large := strings.Repeat("X", 8192)
	addr := startMockRCONServer(t, "secret", false, func(_ string) []string {
		return []string{large}
	})

	client, err := rcon.Dial(addr, "secret", rcon.SetDialTimeout(2*time.Second), rcon.SetDeadline(2*time.Second))
	require.NoError(t, err)
	defer client.Close()

	resp, err := client.Execute("/c rcon.print(data)")
	require.NoError(t, err)
	assert.Equal(t, large, resp)
}
