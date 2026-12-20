package executor

import (
	"bufio"
	"context"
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
	"github.com/urfave/cli/v3"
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
	cmd     *cli.Command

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
	return executor.RunContext(context.Background(), arguments)
}

// RunContext is the context-aware entry point to the cli app.
func (executor *Executor) RunContext(ctx context.Context, arguments []string) error {
	executor.init()

	if err := executor.cmd.Run(ctx, arguments); err != nil && !errors.Is(err, flag.ErrHelp) {
		return fmt.Errorf("cli: %w", err)
	}

	return nil
}

// NewSession parses os args and config file for connection details to
// a remote server. If both address and password were provided without an
// explicit config flag, the configuration file is ignored.
func (executor *Executor) NewSession(cmd *cli.Command) (*config.Session, error) {
	ses := config.Session{
		Address:    cmd.String("address"),
		Password:   cmd.String("password"),
		Type:       cmd.String("type"),
		Log:        cmd.String("log"),
		SkipErrors: cmd.Bool("skip"),
		Timeout:    cmd.Duration("timeout"),
		Retry:      cmd.Int("retry"),
		RetryDelay: cmd.Duration("retry-delay"),
		Quiet:      cmd.Bool("quiet"),
		JSON:       cmd.Bool("json"),
		Variables:  cmd.Bool("variables"),
	}

	if pwFile := cmd.String("password-file"); pwFile != "" && ses.Password == "" {
		raw, err := os.ReadFile(config.ExpandPath(pwFile))
		if err != nil {
			return &ses, fmt.Errorf("password-file: %w", err)
		}
		ses.Password = strings.TrimRight(string(raw), "\r\n")
	}

	if ses.Address != "" && ses.Password != "" && !cmd.IsSet("config") {
		applySessionDefaults(&ses)
		return &ses, nil
	}

	configPath := ""
	if cmd.IsSet("config") {
		configPath = cmd.String("config")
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

	env := cmd.String("env")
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

	if !cmd.IsSet("type") && envCfg.Type != "" {
		ses.Type = envCfg.Type
	}

	if !cmd.IsSet("timeout") && envCfg.Timeout > 0 {
		ses.Timeout = envCfg.Timeout
	}

	if !cmd.IsSet("skip") && envCfg.SkipErrors {
		ses.SkipErrors = envCfg.SkipErrors
	}

	if !cmd.IsSet("retry") && envCfg.Retry > 0 {
		ses.Retry = envCfg.Retry
	}

	if !cmd.IsSet("retry-delay") && envCfg.RetryDelay > 0 {
		ses.RetryDelay = envCfg.RetryDelay
	}

	if !cmd.IsSet("quiet") && envCfg.Quiet {
		ses.Quiet = envCfg.Quiet
	}

	if !cmd.IsSet("json") && envCfg.JSON {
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
	return executor.DialContext(context.Background(), ses)
}

// DialContext connects and authenticates to the remote server using the provided context.
func (executor *Executor) DialContext(ctx context.Context, ses *config.Session) error {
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
	for attempt := range attempts {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		switch ses.Type {
		case config.ProtocolTELNET:
			executor.client, err = telnet.DialContext(
				ctx, ses.Address, ses.Password, telnet.SetDialTimeout(ses.Timeout), telnet.SetDeadline(ses.Timeout))
		case config.ProtocolWebRCON:
			executor.client, err = webrcon.DialContext(
				ctx, ses.Address, ses.Password, webrcon.SetDialTimeout(ses.Timeout), webrcon.SetDeadline(ses.Timeout))
		default:
			executor.client, err = rcon.DialContext(
				ctx, ses.Address, ses.Password, rcon.SetDialTimeout(ses.Timeout), rcon.SetDeadline(ses.Timeout))
		}

		if err == nil {
			return nil
		}

		executor.client = nil
		if attempt+1 < attempts {
			if sleepErr := sleepContext(ctx, delay); sleepErr != nil {
				return sleepErr
			}
		}
	}

	return fmt.Errorf("auth: %w", err)
}

// Execute sends commands to Execute to the remote server and prints the response.
func (executor *Executor) Execute(w io.Writer, ses *config.Session, commands ...string) error {
	return executor.ExecuteContext(context.Background(), w, ses, commands...)
}

// ExecuteContext sends commands to the remote server using the provided context and prints the responses.
func (executor *Executor) ExecuteContext(ctx context.Context, w io.Writer, ses *config.Session, commands ...string) error {
	if len(commands) == 0 {
		return ErrCommandEmpty
	}

	// WebRCON uses a fresh connection per execution.
	if ses.Type == config.ProtocolWebRCON {
		defer func() {
			_ = executor.Close()
		}()
	}

	if err := executor.DialContext(ctx, ses); err != nil {
		return fmt.Errorf("execute: %w", err)
	}

	for i, command := range commands {
		if err := executor.execute(ctx, w, ses, command); err != nil {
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
	return executor.InteractiveContext(context.Background(), r, w, ses)
}

// InteractiveContext runs an interactive session using the provided context.
func (executor *Executor) InteractiveContext(ctx context.Context, r io.Reader, w io.Writer, ses *config.Session) error {
	scanner := newLineScanner(r)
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
		return telnet.DialInteractiveContext(ctx, r, w, ses.Address, ses.Password,
			telnet.SetDialTimeout(ses.Timeout), telnet.SetDeadline(ses.Timeout))
	case "", config.ProtocolRCON, config.ProtocolWebRCON:
		if err := executor.DialContext(ctx, ses); err != nil {
			return err
		}

		_, _ = fmt.Fprintf(w, "Waiting commands for %s (or type %s to exit)\n", ses.Address, CommandQuit)

		if isTTY {
			return executor.interactiveTTY(ctx, ttyFile, w, ses)
		}

		return executor.interactiveLineLoop(ctx, scanner, w, ses)
	default:
		_, _ = fmt.Fprintf(w, "Unsupported protocol type (%q). Allowed %q, %q and %q protocols\n",
			ses.Type, config.ProtocolRCON, config.ProtocolWebRCON, config.ProtocolTELNET)
	}

	return nil
}

func (executor *Executor) interactiveLineLoop(ctx context.Context, scanner *bufio.Scanner, w io.Writer, ses *config.Session) error {
	_, _ = fmt.Fprint(w, "> ")
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		command := scanner.Text()
		if command != "" {
			if command == CommandQuit {
				break
			}

			if err := executor.executeInteractiveCommand(ctx, w, ses, command); err != nil {
				return err
			}
		}

		_, _ = fmt.Fprint(w, "> ")
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read input: %w", err)
	}

	return nil
}

func (executor *Executor) interactiveTTY(ctx context.Context, ttyFile *os.File, w io.Writer, ses *config.Session) error {
	oldState, err := term.MakeRaw(int(ttyFile.Fd()))
	if err != nil {
		// Fall back to plain line reading if raw mode is unavailable.
		return executor.interactiveLineLoop(ctx, newLineScanner(ttyFile), w, ses)
	}
	defer func() { _ = term.Restore(int(ttyFile.Fd()), oldState) }()

	rw := struct {
		io.Reader
		io.Writer
	}{ttyFile, w}
	terminal := term.NewTerminal(rw, "> ")

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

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

		if execErr := executor.executeInteractiveCommand(ctx, terminal, ses, command); execErr != nil {
			return execErr
		}
	}
}

func (executor *Executor) executeInteractiveCommand(ctx context.Context, w io.Writer, ses *config.Session, command string) error {
	err := executor.ExecuteContext(ctx, w, ses, command)
	if err == nil {
		return nil
	}

	// Attempt one automatic reconnect on connection drops (e.g. EOF / broken pipe).
	if ses.Type != config.ProtocolWebRCON && !errors.Is(err, ErrCommandEmpty) && ctx.Err() == nil {
		_ = executor.Close()
		if dialErr := executor.DialContext(ctx, ses); dialErr == nil {
			if retryErr := executor.ExecuteContext(ctx, w, ses, command); retryErr == nil {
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

func newLineScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	const maxScannerBuffer = 1024 * 1024
	scanner.Buffer(make([]byte, 0, 64*1024), maxScannerBuffer)
	return scanner
}

func asTTYFile(r io.Reader) (*os.File, bool) {
	f, ok := r.(*os.File)
	if !ok {
		return nil, false
	}
	return f, term.IsTerminal(int(f.Fd()))
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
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

// init creates a new cli Command.
func (executor *Executor) init() {
	binName := filepath.Base(os.Args[0])
	executor.cmd = &cli.Command{
		Name:      binName,
		Usage:     "CLI for executing queries on a remote server",
		ArgsUsage: "[command1 [command2 ...]]",
		Description: "Can be run in two modes - in the mode of a single query and in terminal mode of reading the " +
			"input stream.\n\n" +
			"To run single mode type commands after options flags. Example:\n  " +
			binName + " -a 127.0.0.1:16260 -p password command1 command2\n\n" +
			"To run terminal mode just do not specify commands to execute. Example:\n  " +
			binName + " -a 127.0.0.1:16260 -p password",
		Version:         executor.version,
		Copyright:       "Copyright (c) 2022 Pavel Korotkiy (outdead), 2026 gOOvER (goover.dev)",
		HideHelpCommand: true,
		Suggest:         true,
		Reader:          executor.r,
		Writer:          executor.w,
		ErrWriter:       executor.errW,
		Flags:           executor.getFlags(),
		Action:          executor.action,
	}
}

// getFlags returns CLI flags to parse.
func (executor *Executor) getFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name:     "address",
			Aliases:  []string{"a"},
			Category: "Connection",
			Usage:    "Set host and port to remote server. Example 127.0.0.1:16260",
			Sources:  cli.EnvVars("RCON_ADDRESS"),
		},
		&cli.StringFlag{
			Name:     "password",
			Aliases:  []string{"p"},
			Category: "Connection",
			Usage:    "Set password to remote server",
			Sources:  cli.EnvVars("RCON_PASSWORD"),
		},
		&cli.StringFlag{
			Name:      "password-file",
			Category:  "Connection",
			TakesFile: true,
			Usage:     "Read RCON password from a file (e.g. /run/secrets/rcon_password)",
			Sources:   cli.EnvVars("RCON_PASSWORD_FILE"),
		},
		&cli.StringFlag{
			Name:     "type",
			Aliases:  []string{"t"},
			Category: "Connection",
			Usage:    "Specify type of connection (rcon, telnet, web)",
			Value:    config.DefaultProtocol,
			Sources:  cli.EnvVars("RCON_TYPE"),
			Validator: func(v string) error {
				switch v {
				case "", config.ProtocolRCON, config.ProtocolTELNET, config.ProtocolWebRCON:
					return nil
				default:
					return fmt.Errorf("unsupported protocol type %q (allowed: %s, %s, %s)",
						v, config.ProtocolRCON, config.ProtocolTELNET, config.ProtocolWebRCON)
				}
			},
		},
		&cli.StringFlag{
			Name:      "config",
			Aliases:   []string{"c"},
			Category:  "Configuration",
			TakesFile: true,
			Usage:     "Path to the configuration file",
			Value:     config.DefaultConfigName,
			Sources:   cli.EnvVars("RCON_CONFIG"),
		},
		&cli.StringFlag{
			Name:     "env",
			Aliases:  []string{"e"},
			Category: "Configuration",
			Usage:    "Config environment with server credentials",
			Value:    config.DefaultConfigEnv,
			Sources:  cli.EnvVars("RCON_ENV"),
		},
		&cli.StringFlag{
			Name:      "log",
			Aliases:   []string{"l"},
			Category:  "Configuration",
			TakesFile: true,
			Usage:     "Path to the log file. If not specified it is taken from the config",
			Sources:   cli.EnvVars("RCON_LOG"),
		},
		&cli.DurationFlag{
			Name:     "timeout",
			Aliases:  []string{"T"},
			Category: "Execution",
			Usage:    "Set dial and execute timeout",
			Value:    config.DefaultTimeout,
			Sources:  cli.EnvVars("RCON_TIMEOUT"),
			Validator: func(d time.Duration) error {
				if d <= 0 {
					return errors.New("timeout must be greater than 0")
				}
				return nil
			},
		},
		&cli.IntFlag{
			Name:     "retry",
			Aliases:  []string{"r"},
			Category: "Execution",
			Usage:    "Number of retry attempts on connection or execution failure",
			Value:    0,
			Sources:  cli.EnvVars("RCON_RETRY"),
			Validator: func(n int) error {
				if n < 0 {
					return errors.New("retry must be >= 0")
				}
				return nil
			},
		},
		&cli.DurationFlag{
			Name:     "retry-delay",
			Category: "Execution",
			Usage:    "Delay between retry attempts",
			Value:    config.DefaultRetryDelay,
			Sources:  cli.EnvVars("RCON_RETRY_DELAY"),
			Validator: func(d time.Duration) error {
				if d <= 0 {
					return errors.New("retry-delay must be greater than 0")
				}
				return nil
			},
		},
		&cli.BoolFlag{
			Name:     "skip",
			Aliases:  []string{"s"},
			Category: "Execution",
			Usage:    "Skip errors and run next command",
		},
		&cli.BoolFlag{
			Name:     "quiet",
			Aliases:  []string{"q"},
			Category: "Output",
			Usage:    "Suppress command response output on stdout",
		},
		&cli.BoolFlag{
			Name:     "json",
			Category: "Output",
			Usage:    "Format command responses as JSON lines",
		},
		&cli.BoolFlag{
			Name:     "variables",
			Aliases:  []string{"V"},
			Category: "Output",
			Usage:    "Print stored variables and exit",
			Value:    false,
		},
	}
}

// action executes when no subcommands are specified.
func (executor *Executor) action(ctx context.Context, cmd *cli.Command) error {
	ses, err := executor.NewSession(cmd)
	if err != nil {
		return err
	}

	if ses.Variables {
		executor.printVariables(ses, cmd)

		return nil
	}

	commands := cmd.Args().Slice()
	if len(commands) == 0 {
		return executor.InteractiveContext(ctx, executor.r, executor.w, ses)
	}

	if ses.Address == "" {
		return ErrEmptyAddress
	}

	if ses.Password == "" {
		return ErrEmptyPassword
	}

	return executor.ExecuteContext(ctx, executor.w, ses, commands...)
}

// execute sends command to Execute to the remote server and prints the response.
func (executor *Executor) execute(ctx context.Context, w io.Writer, ses *config.Session, command string) error {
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

	for attempt := range attempts {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		result, err = executor.client.Execute(command)
		if err == nil {
			break
		}
		if attempt+1 < attempts {
			if sleepErr := sleepContext(ctx, delay); sleepErr != nil {
				return sleepErr
			}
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

func (executor *Executor) printVariables(ses *config.Session, cmd *cli.Command) {
	_, _ = fmt.Fprint(executor.w, "Got Print Variables param.\n")
	_ = ses.Print(executor.w)

	_, _ = fmt.Fprint(executor.w, "\nPrint other variables:\n")
	_, _ = fmt.Fprintf(executor.w, "Path to config file (if used): %s\n", cmd.String("config"))
	_, _ = fmt.Fprintf(executor.w, "Config environment: %s\n", cmd.String("env"))
}
