package executor

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/goover-dev/rcon-cli/internal/config"
	"github.com/goover-dev/rcon-cli/internal/logger"
	"github.com/goover-dev/rcon-cli/internal/rcon"
	"github.com/goover-dev/rcon-cli/internal/telnet"
	"github.com/goover-dev/rcon-cli/internal/webrcon"
	"github.com/urfave/cli/v2"
	"golang.org/x/term"
)

// CommandQuit is the command for exit from Interactive mode.
const CommandQuit = ":q"

// CommandsResponseSeparator is symbols that is written between responses of
// several commands if more than one command was called.
const CommandsResponseSeparator = "--------"

// Errors.
var (
	// ErrEmptyAddress is returned when executed command without setting address
	// in single mode.
	ErrEmptyAddress = errors.New("address is not set: to set address add -a host:port")

	// ErrEmptyPassword is returned when executed command without setting password
	// in single mode.
	ErrEmptyPassword = errors.New("password is not set: to set password add -p password")

	// ErrCommandEmpty is returned when executed command length equal 0.
	ErrCommandEmpty = errors.New("command is not set")
)

// ExecuteCloser is the interface that groups Execute and Close methods.
type ExecuteCloser interface {
	Execute(command string) (string, error)
	Close() error
}

// Executor is a cli commands execute wrapper.
type Executor struct {
	version string
	r       io.Reader
	w       io.Writer
	errW    io.Writer
	app     *cli.App

	mu     sync.Mutex
	client ExecuteCloser
}

// NewExecutor creates a new Executor.
func NewExecutor(r io.Reader, w io.Writer, version string) *Executor {
	return &Executor{
		version: version,
		r:       r,
		w:       w,
		errW:    w,
	}
}

// SetErrorWriter sets a dedicated writer for warnings and non-fatal errors (e.g. os.Stderr).
func (executor *Executor) SetErrorWriter(w io.Writer) {
	if w != nil {
		executor.errW = w
	}
}

// Run is the entry point to the cli app.
func (executor *Executor) Run(arguments []string) error {
	executor.init()

	if err := executor.app.Run(arguments); err != nil && !errors.Is(err, flag.ErrHelp) {
		return fmt.Errorf("cli: %w", err)
	}

	return nil
}

// NewSession parses os args and config file for connection details to
// a remote server. If both address and password were provided without an
// explicit config flag, the configuration file is ignored.
func (executor *Executor) NewSession(c *cli.Context) (*config.Session, error) {
	ses := config.Session{
		Address:    c.String("address"),
		Password:   c.String("password"),
		Type:       c.String("type"),
		Log:        c.String("log"),
		SkipErrors: c.Bool("skip"),
		Timeout:    c.Duration("timeout"),
		Retry:      c.Int("retry"),
		RetryDelay: c.Duration("retry-delay"),
		Quiet:      c.Bool("quiet"),
		JSON:       c.Bool("json"),
		Variables:  c.Bool("variables"),
	}

	if pwFile := c.String("password-file"); pwFile != "" && ses.Password == "" {
		raw, err := os.ReadFile(config.ExpandPath(pwFile))
		if err != nil {
			return &ses, fmt.Errorf("password-file: %w", err)
		}
		ses.Password = strings.TrimRight(string(raw), "\r\n")
	}

	if ses.Address != "" && ses.Password != "" && !c.IsSet("config") {
		applySessionDefaults(&ses)
		return &ses, nil
	}

	configPath := ""
	if c.IsSet("config") {
		configPath = c.String("config")
	}

	cfg, err := config.NewConfig(configPath)
	if err != nil {
		return &ses, fmt.Errorf("config: %w", err)
	}

	if resolvedPath := config.ResolveConfigPath(configPath); resolvedPath != "" {
		if warn := config.CheckFilePermissions(resolvedPath); warn != "" {
			_, _ = fmt.Fprintln(executor.errW, warn)
		}
	}

	env := c.String("env")
	if env == "" {
		env = config.DefaultConfigEnv
	}

	envCfg := (*cfg)[env]

	// Get variables from config environment if flags are not explicitly defined.
	if ses.Address == "" {
		ses.Address = envCfg.Address
	}

	if ses.Password == "" {
		ses.Password = envCfg.Password
	}

	if ses.Log == "" {
		ses.Log = envCfg.Log
	}

	if !c.IsSet("type") && envCfg.Type != "" {
		ses.Type = envCfg.Type
	}

	if !c.IsSet("timeout") && envCfg.Timeout > 0 {
		ses.Timeout = envCfg.Timeout
	}

	if !c.IsSet("skip") && envCfg.SkipErrors {
		ses.SkipErrors = envCfg.SkipErrors
	}

	if !c.IsSet("retry") && envCfg.Retry > 0 {
		ses.Retry = envCfg.Retry
	}

	if !c.IsSet("retry-delay") && envCfg.RetryDelay > 0 {
		ses.RetryDelay = envCfg.RetryDelay
	}

	if !c.IsSet("quiet") && envCfg.Quiet {
		ses.Quiet = envCfg.Quiet
	}

	if !c.IsSet("json") && envCfg.JSON {
		ses.JSON = envCfg.JSON
	}

	applySessionDefaults(&ses)

	return &ses, nil
}

func applySessionDefaults(ses *config.Session) {
	if ses.Type == "" {
		ses.Type = config.DefaultProtocol
	}
	if ses.Timeout <= 0 {
		ses.Timeout = config.DefaultTimeout
	}
	if ses.Retry < 0 {
		ses.Retry = 0
	}
	if ses.RetryDelay <= 0 {
		ses.RetryDelay = config.DefaultRetryDelay
	}
}

// Dial sends auth request for remote server. Returns an error if
// address or password is incorrect.
func (executor *Executor) Dial(ses *config.Session) error {
	executor.mu.Lock()
	defer executor.mu.Unlock()

	if executor.client != nil {
		return nil
	}

	attempts := 1 + max(ses.Retry, 0)
	delay := ses.RetryDelay
	if delay <= 0 {
		delay = config.DefaultRetryDelay
	}

	var err error
	for attempt := 1; attempt <= attempts; attempt++ {
		switch ses.Type {
		case config.ProtocolTELNET:
			executor.client, err = telnet.Dial(
				ses.Address, ses.Password, telnet.SetDialTimeout(ses.Timeout), telnet.SetDeadline(ses.Timeout))
		case config.ProtocolWebRCON:
			executor.client, err = webrcon.Dial(
				ses.Address, ses.Password, webrcon.SetDialTimeout(ses.Timeout), webrcon.SetDeadline(ses.Timeout))
		default:
			executor.client, err = rcon.Dial(
				ses.Address, ses.Password, rcon.SetDialTimeout(ses.Timeout), rcon.SetDeadline(ses.Timeout))
		}

		if err == nil {
			return nil
		}

		executor.client = nil
		if attempt < attempts {
			time.Sleep(delay)
		}
	}

	return fmt.Errorf("auth: %w", err)
}

// Execute sends commands to Execute to the remote server and prints the response.
func (executor *Executor) Execute(w io.Writer, ses *config.Session, commands ...string) error {
	if len(commands) == 0 {
		return ErrCommandEmpty
	}

	// WebRCON uses a fresh connection per execution.
	if ses.Type == config.ProtocolWebRCON {
		defer func() {
			_ = executor.Close()
		}()
	}

	if err := executor.Dial(ses); err != nil {
		return fmt.Errorf("execute: %w", err)
	}

	for i, command := range commands {
		if err := executor.execute(w, ses, command); err != nil {
			return err
		}

		if i+1 != len(commands) && !ses.Quiet && !ses.JSON {
			_, _ = fmt.Fprintln(w, CommandsResponseSeparator)
		}
	}

	return nil
}

// Interactive reads stdin, parses commands, executes them on remote server
// and prints the responses. Supports hidden password input and command history
// when attached to a TTY.
func (executor *Executor) Interactive(r io.Reader, w io.Writer, ses *config.Session) error {
	scanner := bufio.NewScanner(r)
	const maxScannerBuffer = 1024 * 1024
	scanner.Buffer(make([]byte, 0, 64*1024), maxScannerBuffer)

	ttyFile, isTTY := asTTYFile(r)

	if ses.Address == "" {
		_, _ = fmt.Fprint(w, "Enter remote host and port [ip:port]: ")
		if scanner.Scan() {
			ses.Address = strings.TrimSpace(scanner.Text())
		}
	}

	if ses.Password == "" {
		_, _ = fmt.Fprint(w, "Enter password: ")
		if isTTY {
			pwBytes, err := term.ReadPassword(int(ttyFile.Fd()))
			_, _ = fmt.Fprintln(w)
			if err != nil {
				return fmt.Errorf("read password: %w", err)
			}
			ses.Password = strings.TrimSpace(string(pwBytes))
		} else if scanner.Scan() {
			ses.Password = strings.TrimSpace(scanner.Text())
		}
	}

	if ses.Type == "" {
		_, _ = fmt.Fprint(w, "Enter protocol type (empty for rcon): ")
		if scanner.Scan() {
			ses.Type = strings.TrimSpace(scanner.Text())
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read input: %w", err)
	}

	switch ses.Type {
	case config.ProtocolTELNET:
		return telnet.DialInteractive(r, w, ses.Address, ses.Password,
			telnet.SetDialTimeout(ses.Timeout), telnet.SetDeadline(ses.Timeout))
	case "", config.ProtocolRCON, config.ProtocolWebRCON:
		if err := executor.Dial(ses); err != nil {
			return err
		}

		_, _ = fmt.Fprintf(w, "Waiting commands for %s (or type %s to exit)\n", ses.Address, CommandQuit)

		if isTTY {
			return executor.interactiveTTY(ttyFile, w, ses)
		}

		_, _ = fmt.Fprint(w, "> ")
		for scanner.Scan() {
			command := scanner.Text()
			if command != "" {
				if command == CommandQuit {
					break
				}

				if err := executor.executeInteractiveCommand(w, ses, command); err != nil {
					return err
				}
			}

			_, _ = fmt.Fprint(w, "> ")
		}

		if err := scanner.Err(); err != nil {
			return fmt.Errorf("read input: %w", err)
		}
	default:
		_, _ = fmt.Fprintf(w, "Unsupported protocol type (%q). Allowed %q, %q and %q protocols\n",
			ses.Type, config.ProtocolRCON, config.ProtocolWebRCON, config.ProtocolTELNET)
	}

	return nil
}

func (executor *Executor) interactiveTTY(ttyFile *os.File, w io.Writer, ses *config.Session) error {
	oldState, err := term.MakeRaw(int(ttyFile.Fd()))
	if err != nil {
		// Fall back to plain line reading if raw mode is unavailable.
		scanner := bufio.NewScanner(ttyFile)
		_, _ = fmt.Fprint(w, "> ")
		for scanner.Scan() {
			cmd := scanner.Text()
			if cmd == CommandQuit {
				break
			}
			if cmd != "" {
				if execErr := executor.executeInteractiveCommand(w, ses, cmd); execErr != nil {
					return execErr
				}
			}
			_, _ = fmt.Fprint(w, "> ")
		}
		return scanner.Err()
	}
	defer func() { _ = term.Restore(int(ttyFile.Fd()), oldState) }()

	rw := struct {
		io.Reader
		io.Writer
	}{ttyFile, w}
	terminal := term.NewTerminal(rw, "> ")

	for {
		line, readErr := terminal.ReadLine()
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("read input: %w", readErr)
		}

		command := strings.TrimSpace(line)
		if command == "" {
			continue
		}
		if command == CommandQuit {
			return nil
		}

		if execErr := executor.executeInteractiveCommand(terminal, ses, command); execErr != nil {
			return execErr
		}
	}
}

func (executor *Executor) executeInteractiveCommand(w io.Writer, ses *config.Session, command string) error {
	err := executor.Execute(w, ses, command)
	if err == nil {
		return nil
	}

	// Attempt one automatic reconnect on connection drops (e.g. EOF / broken pipe).
	if ses.Type != config.ProtocolWebRCON && !errors.Is(err, ErrCommandEmpty) {
		_ = executor.Close()
		if dialErr := executor.Dial(ses); dialErr == nil {
			if retryErr := executor.Execute(w, ses, command); retryErr == nil {
				return nil
			} else {
				err = retryErr
			}
		}
	}

	if ses.SkipErrors {
		_, _ = fmt.Fprintln(executor.errW, err)
		return nil
	}

	return err
}

func asTTYFile(r io.Reader) (*os.File, bool) {
	f, ok := r.(*os.File)
	if !ok {
		return nil, false
	}
	return f, term.IsTerminal(int(f.Fd()))
}

// Close closes connection to remote server.
func (executor *Executor) Close() error {
	executor.mu.Lock()
	defer executor.mu.Unlock()

	if executor.client != nil {
		err := executor.client.Close()
		executor.client = nil
		return err
	}

	return nil
}

// init creates a new cli Application.
func (executor *Executor) init() {
	app := cli.NewApp()
	app.Usage = "CLI for executing queries on a remote server"
	app.Description = "Can be run in two modes - in the mode of a single query and in terminal mode of reading the " +
		"input stream. \n\n" + "To run single mode type commands after options flags. Example: \n" +
		filepath.Base(os.Args[0]) + " -a 127.0.0.1:16260 -p password command1 command2 \n\n" +
		"To run terminal mode just do not specify commands to execute. Example: \n" +
		filepath.Base(os.Args[0]) + " -a 127.0.0.1:16260 -p password"
	app.Version = executor.version
	app.Copyright = "Copyright (c) 2022 Pavel Korotkiy (outdead), 2026 gOOvER (goover.dev)"
	app.HideHelpCommand = true
	app.Flags = executor.getFlags()
	app.Action = executor.action

	executor.app = app
}

// getFlags returns CLI flags to parse.
func (executor *Executor) getFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name:    "address",
			Aliases: []string{"a"},
			Usage:   "Set host and port to remote server. Example 127.0.0.1:16260",
			EnvVars: []string{"RCON_ADDRESS"},
		},
		&cli.StringFlag{
			Name:    "password",
			Aliases: []string{"p"},
			Usage:   "Set password to remote server",
			EnvVars: []string{"RCON_PASSWORD"},
		},
		&cli.StringFlag{
			Name:    "password-file",
			Usage:   "Read RCON password from a file (e.g. /run/secrets/rcon_password)",
			EnvVars: []string{"RCON_PASSWORD_FILE"},
		},
		&cli.StringFlag{
			Name:    "type",
			Aliases: []string{"t"},
			Usage:   "Specify type of connection",
			Value:   config.DefaultProtocol,
			EnvVars: []string{"RCON_TYPE"},
		},
		&cli.StringFlag{
			Name:    "log",
			Aliases: []string{"l"},
			Usage:   "Path to the log file. If not specified it is taken from the config",
			EnvVars: []string{"RCON_LOG"},
		},
		&cli.StringFlag{
			Name:    "config",
			Aliases: []string{"c"},
			Usage:   "Path to the configuration file",
			Value:   config.DefaultConfigName,
			EnvVars: []string{"RCON_CONFIG"},
		},
		&cli.StringFlag{
			Name:    "env",
			Aliases: []string{"e"},
			Usage:   "Config environment with server credentials",
			Value:   config.DefaultConfigEnv,
			EnvVars: []string{"RCON_ENV"},
		},
		&cli.BoolFlag{
			Name:    "skip",
			Aliases: []string{"s"},
			Usage:   "Skip errors and run next command",
		},
		&cli.DurationFlag{
			Name:    "timeout",
			Aliases: []string{"T"},
			Usage:   "Set dial and execute timeout",
			Value:   config.DefaultTimeout,
			EnvVars: []string{"RCON_TIMEOUT"},
		},
		&cli.IntFlag{
			Name:    "retry",
			Aliases: []string{"r"},
			Usage:   "Number of retry attempts on connection or execution failure",
			Value:   0,
			EnvVars: []string{"RCON_RETRY"},
		},
		&cli.DurationFlag{
			Name:    "retry-delay",
			Usage:   "Delay between retry attempts",
			Value:   config.DefaultRetryDelay,
			EnvVars: []string{"RCON_RETRY_DELAY"},
		},
		&cli.BoolFlag{
			Name:    "quiet",
			Aliases: []string{"q"},
			Usage:   "Suppress command response output on stdout",
		},
		&cli.BoolFlag{
			Name:  "json",
			Usage: "Format command responses as JSON lines",
		},
		&cli.BoolFlag{
			Name:    "variables",
			Aliases: []string{"V"},
			Usage:   "Print stored variables and exit",
			Value:   false,
		},
	}
}

// action executes when no subcommands are specified.
func (executor *Executor) action(c *cli.Context) error {
	ses, err := executor.NewSession(c)
	if err != nil {
		return err
	}

	if ses.Variables {
		executor.printVariables(ses, c)

		return nil
	}

	commands := c.Args().Slice()
	if len(commands) == 0 {
		return executor.Interactive(executor.r, executor.w, ses)
	}

	if ses.Address == "" {
		return ErrEmptyAddress
	}

	if ses.Password == "" {
		return ErrEmptyPassword
	}

	return executor.Execute(executor.w, ses, commands...)
}

// execute sends command to Execute to the remote server and prints the response.
func (executor *Executor) execute(w io.Writer, ses *config.Session, command string) error {
	if command == "" {
		return ErrCommandEmpty
	}

	attempts := 1 + max(ses.Retry, 0)
	delay := ses.RetryDelay
	if delay <= 0 {
		delay = config.DefaultRetryDelay
	}

	var result string
	var err error

	for attempt := 1; attempt <= attempts; attempt++ {
		result, err = executor.client.Execute(command)
		if err == nil {
			break
		}
		if attempt < attempts {
			time.Sleep(delay)
		}
	}

	result = strings.TrimSpace(result)
	if !ses.Quiet {
		if ses.JSON {
			payload := struct {
				Address  string `json:"address"`
				Command  string `json:"command"`
				Response string `json:"response"`
				Error    string `json:"error,omitempty"`
			}{
				Address:  ses.Address,
				Command:  command,
				Response: result,
			}
			if err != nil {
				payload.Error = err.Error()
			}
			if raw, mErr := json.Marshal(payload); mErr == nil {
				_, _ = fmt.Fprintln(w, string(raw))
			}
		} else if result != "" {
			_, _ = fmt.Fprintln(w, result)
		}
	}

	if err != nil {
		if ses.SkipErrors {
			if !ses.JSON {
				_, _ = fmt.Fprintln(executor.errW, fmt.Errorf("execute: %w", err))
			}
		} else {
			return fmt.Errorf("execute: %w", err)
		}
	}

	if err = logger.Write(ses.Log, ses.Address, command, result); err != nil {
		_, _ = fmt.Fprintln(executor.errW, fmt.Errorf("log: %w", err))
	}

	return nil
}

func (executor *Executor) printVariables(ses *config.Session, c *cli.Context) {
	_, _ = fmt.Fprint(executor.w, "Got Print Variables param.\n")
	_ = ses.Print(executor.w)

	_, _ = fmt.Fprint(executor.w, "\nPrint other variables:\n")
	_, _ = fmt.Fprintf(executor.w, "Path to config file (if used): %s\n", c.String("config"))
	_, _ = fmt.Fprintf(executor.w, "Config environment: %s\n", c.String("env"))
}
