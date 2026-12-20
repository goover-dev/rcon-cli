package config

import (
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// Allowed protocols.
const (
	ProtocolRCON    = "rcon"
	ProtocolTELNET  = "telnet"
	ProtocolWebRCON = "web"
)

// DefaultProtocol contains the default protocol for connecting to a
// remote server.
const DefaultProtocol = ProtocolRCON

// DefaultTimeout contains the default dial and execute timeout.
const DefaultTimeout = 10 * time.Second

// DefaultRetryDelay contains the default delay between retry attempts.
const DefaultRetryDelay = 2 * time.Second

// Session contains details for making a request on a remote server.
type Session struct {
	Address  string `json:"address" yaml:"address"`
	Password string `json:"password" yaml:"password"`
	// Log is the name of the file to which requests will be logged.
	// If not specified, no logging will be performed.
	Log        string        `json:"log" yaml:"log"`
	Type       string        `json:"type" yaml:"type"`
	SkipErrors bool          `json:"skip_errors" yaml:"skip_errors"`
	Timeout    time.Duration `json:"timeout" yaml:"timeout"`
	Retry      int           `json:"retry" yaml:"retry"`
	RetryDelay time.Duration `json:"retry_delay" yaml:"retry_delay"`
	Quiet      bool          `json:"quiet" yaml:"quiet"`
	JSON       bool          `json:"json" yaml:"json"`
	Variables  bool          `json:"-" yaml:"-"`
}

func (s *Session) Print(w io.Writer) error {
	redacted := *s
	if redacted.Password != "" {
		redacted.Password = "***"
	}

	js, err := json.MarshalIndent(&redacted, "", "  ") //nolint:gosec // Password is explicitly redacted above
	if err != nil {
		return err
	}

	_, _ = fmt.Fprint(w, "Print session:\n")
	_, _ = fmt.Fprint(w, string(js)+"\n")

	return nil
}
