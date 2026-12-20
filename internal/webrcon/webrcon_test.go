package webrcon_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/goover-dev/rcon-cli/internal/webrcon"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func startMockWebRCONServer(t *testing.T, expectedPassword string) string {
	t.Helper()
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimPrefix(r.URL.EscapedPath(), "/")
		got, err := url.PathUnescape(raw)
		if err != nil || got != expectedPassword {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		for {
			var req struct {
				Identifier int32  `json:"Identifier"`
				Message    string `json:"Message"`
			}
			if err := conn.ReadJSON(&req); err != nil {
				return
			}
			// Simulate an asynchronous Rust server log broadcast (Identifier 0) before the real reply.
			_ = conn.WriteJSON(map[string]any{
				"Identifier": 0,
				"Message":    "[EAC] Async server log line",
				"Type":       "Log",
			})
			_ = conn.WriteJSON(map[string]any{
				"Identifier": req.Identifier,
				"Message":    "WEB_OK: " + req.Message,
				"Type":       "Generic",
			})
		}
	}))
	t.Cleanup(srv.Close)

	return strings.TrimPrefix(srv.URL, "http://")
}

func TestDialWithSpecialCharactersInPassword(t *testing.T) {
	pw := "p@ss#w%rd/1?2&3"
	addr := startMockWebRCONServer(t, pw)

	client, err := webrcon.Dial(addr, pw, webrcon.SetDialTimeout(2*time.Second), webrcon.SetDeadline(2*time.Second))
	require.NoError(t, err)
	defer client.Close()

	resp, err := client.Execute("status")
	require.NoError(t, err)
	assert.Equal(t, "WEB_OK: status", resp)
}

func TestDialWrongPassword(t *testing.T) {
	addr := startMockWebRCONServer(t, "secret")

	_, err := webrcon.Dial(addr, "wrong", webrcon.SetDialTimeout(2*time.Second), webrcon.SetDeadline(2*time.Second))
	assert.ErrorIs(t, err, webrcon.ErrAuthFailed)
}
