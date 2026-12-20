package telnet_test

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/goover-dev/rcon-cli/internal/telnet"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func startMockTelnetServer(t *testing.T, expectedPassword string) string {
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
				_, _ = fmt.Fprint(c, "Please enter password:\r\n")
				scanner := bufio.NewScanner(c)
				if !scanner.Scan() {
					return
				}
				if strings.TrimSpace(scanner.Text()) != expectedPassword {
					_, _ = fmt.Fprint(c, "Password incorrect, please try again:\r\n")
					return
				}
				_, _ = fmt.Fprint(c, "Logon successful.\r\n")
				_, _ = fmt.Fprint(c, "*** Connected with 7DTD server.\r\nPress 'help' to get a list of all commands.\r\n")
				for scanner.Scan() {
					cmd := strings.TrimSpace(scanner.Text())
					_, _ = fmt.Fprintf(c, "OK: %s\r\n", cmd)
				}
			}(conn)
		}
	}()

	return ln.Addr().String()
}

func TestDialAndExecuteMultiWordQuoted(t *testing.T) {
	addr := startMockTelnetServer(t, "secret123")

	client, err := telnet.Dial(addr, "secret123", telnet.SetDialTimeout(2*time.Second), telnet.SetDeadline(2*time.Second))
	require.NoError(t, err)
	defer client.Close()

	resp, err := client.Execute(`say "Hello World"`)
	require.NoError(t, err)
	assert.Equal(t, `OK: say "Hello World"`, resp)
}

func TestDialWrongPassword(t *testing.T) {
	addr := startMockTelnetServer(t, "secret123")

	_, err := telnet.Dial(addr, "wrong", telnet.SetDialTimeout(2*time.Second), telnet.SetDeadline(2*time.Second))
	assert.ErrorIs(t, err, telnet.ErrAuthFailed)
}
