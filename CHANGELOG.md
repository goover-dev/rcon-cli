# Changelog
All notable changes to this project will be documented in this file.

**ATTN**: This project uses [semantic versioning](http://semver.org/).

## [Unreleased]
### Added
- Discord badge & support links (`https://dsc.gg/goover`) in `README.md`, `CONTRIBUTORS.md`, and `.github/ISSUE_TEMPLATE/config.yml`.

## [v1.0.0] - 2026-12-20
### Added
- Environment variable support for all connection flags (`RCON_ADDRESS`, `RCON_PASSWORD`, `RCON_PASSWORD_FILE`, `RCON_TYPE`, `RCON_LOG`, `RCON_CONFIG`, `RCON_ENV`, `RCON_TIMEOUT`, `RCON_RETRY`, `RCON_RETRY_DELAY`).
- `--password-file` flag to load RCON passwords securely from secret files.
- `--retry` / `-r` and `--retry-delay` flags (and config fields `retry` / `retry_delay`) for automatic retries on transient connection or execution errors.
- `--quiet` / `-q` and `--json` output flags (plus `quiet` / `json` config fields) for scripting and monitoring.
- GitHub Issue/PR templates and project branding assets (`.github/assets/logo.svg`, `logo.png`, `social-banner.png`).
- Hidden password input and arrow-key command history in interactive TTY mode via `golang.org/x/term`, plus automatic reconnect on connection drops.
- Graceful `SIGINT`/`SIGTERM` shutdown handling and dedicated `stderr` output for warnings and non-fatal errors.
- Self-contained, concurrency-safe protocol clients (`internal/rcon`, `internal/telnet`, `internal/webrcon`) replacing all unmaintained `github.com/gorcon/*` dependencies:
  - Source RCON: handles double auth-response packets, multi-packet responses (>4 KB), oversized single packets up to 1 MiB (Factorio/Minecraft/ARK), and leading empty `ID=0` packets (Conan Exiles).
  - WebRCON: escapes special characters in passwords via `url.PathEscape` (fixes Rust passwords containing `#`, `%`, `?`, `/`, `&`) and strictly filters asynchronous `Identifier=0` server log broadcasts.
  - Telnet: mutex-protected client eliminating upstream `bytes.Buffer` data races and draining post-login MOTD banners (7 Days to Die).
- Automatic optional config file discovery (`./rcon.yaml`, `~/.config/rcon/rcon.yaml`, `~/rcon.yaml`, executable directory, `/etc/rcon.yaml`) with world-readable permission warnings on Unix.
- Tilde (`~`) and environment variable (`$HOME`, etc.) expansion for config and log paths.
- Context-aware cancellation across CLI, protocol dialers (`DialContext`), interactive sessions, and retry waits via `signal.NotifyContext`.
- Grouped `--help` flag categories, flag-level validation (`--type`, `--timeout`, `--retry`, `--retry-delay`), and typo suggestions via `urfave/cli/v3`.
- Multi-arch release builds (`linux/arm64`, `freebsd/amd64`) with `SHA256SUMS`, GHCR multi-arch Docker images (`ghcr.io/goover-dev/rcon-cli`), `govulncheck`, `golangci-lint` v2 (with `modernize`), `trivy` container scanning, `.github/dependabot.yml`, and `.github/FUNDING.yml`.
- [`CONTRIBUTORS.md`](CONTRIBUTORS.md) and simplified root [`Makefile`](Makefile).

### Changed
- Switched Go module path to `github.com/goover-dev/rcon-cli`, renamed entrypoint from `cmd/gorcon` to `cmd/rcon`, and upgraded Go toolchain to `1.27`.
- Migrated CLI framework from `urfave/cli/v2` to `urfave/cli/v3` (`v3.16.0`) and YAML parser from archived `gopkg.in/yaml.v3` to `go.yaml.in/yaml/v3` (`v3.0.6`), updating all dependencies (`gorilla/websocket` v1.5.3, `stretchr/testify` v1.12.1, `golang.org/x/term` v0.49.0, `golang.org/x/sys` v0.51.0).
- Adopted modern Go 1.26/1.27 idioms (`errors.AsType[net.Error]`, `for range` integer loops, `max` builtin, `atomic.Int32`).
- Modernized Docker image to Debian 13 (`trixie-slim`) with static `CGO_ENABLED=0` binary, non-root `rcon` user, and `/usr/local/bin/rcon-cli` symlink.
- Modernized GitHub Actions CI & automated release workflow.

### Fixed
- Config file fields `type`, `timeout`, and `skip_errors` are now honored when not explicitly overridden via CLI flags or environment variables.
- Default config loading no longer overwrites parsed config or fails when `rcon.yaml` is absent in the current working directory.
- Fixed Windows path handling (`filepath.Ext`/`filepath.Join`) and interactive input reading (passwords with spaces, `scanner.Err()` checks, `--skip` in interactive mode).
- Fixed Docker build `ldflags` symbol (`main.Version` instead of `main.ServiceVersion`) and typo in `--variables` output.

### Security
- Redacted passwords (`***`) in `--variables` (`-V`) output.
- Hardened log directory (`0750`) and log file (`0600`) permissions and eliminated TOCTOU race in `logger.OpenFile`.
- Replaced `md5sum` with `sha256sum` for release archives.

## [v0.10.3] - 2023-03-11
### Added
- Added folder creation for logs.

### Fixed
- Fixed default value to config flag.

### Updated
- Updated Go modules (go1.19).
- Updated golang-ci linter (1.50.1).
- Updated dependencies.

## [v0.10.2] - 2022-03-09
### Added
- Added `--timeout, -T` flag, allowed to set dial and execute timeout.
- Added Makefile.

## [v0.10.1] - 2021-11-13
### Fixed
- Fixed close connection panic #19 

## [v0.10.0] - 2021-09-09
### Added
- Added `--skip, -s` flag, allowed to skip error on multiple commands or in terminal mode.

### Changed
- Create one keep alive connection in terminal mode.

## [v0.9.1] - 2021-03-14
### Added
- Added Dockerfile. 

### Changed
- Disabled CGO in release script.

## [v0.9.0] - 2020-12-20
### Added
- Added config validation. 
- Added config JSON format supporting. 
- Added protocol type asking in interactive mode.
- Added protocol type validation in interactive mode.
- Added the ability to send several commands in a row with one request #10

### Changed
- Removed `-c value, --command value` flag. It replaced to commands without flags.
- Flag `--cfg value` replaced to `-c value, --config value` flag. 

## [v0.8.1] - 2020-11-17
### Added
- Added tests for real servers. Servers list: `Project Zomboid`, `7 Days to Die`, `Rust`. 
- Added removing part of the constantly repeated data from `7 Days to Die` response ([details](https://github.com/gorcon/telnet/issues/1)). 

## [v0.8.0-beta.2] - 2020-10-18
### Added
- Added interactive mode for Web RCON #12.

### Fixed
- Fixed response for another request for Rust server #13.

## [v0.8.0-beta] - 2020-10-18
### Added
- Added Rust Web RCON support #8. Add `-t web` argument when execute `rcon` cli.

### Changed
- Code and tests refactoring.

### Fixed
- Fixed changelog.

## [v0.7.0] - 2020-10-10
### Added
- Added support amd64 darwin compilation.
- Added 7 Days to Die support #5. Add `-t telnet` argument when execute `rcon` cli.

## [v0.6.0] - 2020-07-10
### Fixed
- Fix `Conan Exiles "response for another request" error` bug #6.

## [v0.5.0] - 2020-06-18
### Fixed
- Correction of text after AutoCorrect.

### Added
- More tests.
- Add Go modules (go1.13).
- Add golang-ci linter.

## [v0.4.0] - 2019-08-05
### Added
- Added argument `-l`, `--log` to pass custom log path/name. Argument has higher priority .
than entry in configuration file.
- Added interactive opportunity to enter server address and password.

## [v0.3.0] - 2019-07-28
### Added
- Print error messages for missed address and password arguments.
- Added argument `--cfg` to pass custom config path/name.
- Check of parameters of authorization of a remote server before launching interactive mode. 
- Added rcon.yaml as config sample.
- Added log variable to config file that enables logs for requests and responses for remote server.

### Removed
- Remove `rcon-upx` from release.
- Remove 'cli' command to run in interactive mode. For use interactive mode run `rcon` without `-c` argument.

## [v0.2.0] - 2019-07-27
### Added
- Added environments to config.

### Fixed
- Fix global options in interactive mode.

## v0.1.0 - 2019-07-22
### Added
- Initial implementation.

[Unreleased]: https://github.com/goover-dev/rcon-cli/compare/v1.0.0...HEAD
[v1.0.0]: https://github.com/goover-dev/rcon-cli/compare/v0.10.3...v1.0.0
[v0.10.3]: https://github.com/gorcon/rcon-cli/compare/v0.10.2...v0.10.3
[v0.10.2]: https://github.com/gorcon/rcon-cli/compare/v0.10.1...v0.10.2
[v0.10.1]: https://github.com/gorcon/rcon-cli/compare/v0.10.0...v0.10.1
[v0.10.0]: https://github.com/gorcon/rcon-cli/compare/v0.9.1...v0.10.0
[v0.9.1]: https://github.com/gorcon/rcon-cli/compare/v0.9.0...v0.9.1
[v0.9.0]: https://github.com/gorcon/rcon-cli/compare/v0.8.1...v0.9.0
[v0.8.1]: https://github.com/gorcon/rcon-cli/compare/v0.8.0-beta.2...v0.8.1
[v0.8.0-beta.2]: https://github.com/gorcon/rcon-cli/compare/v0.8.0-beta...v0.8.0-beta.2
[v0.8.0-beta]: https://github.com/gorcon/rcon-cli/compare/v0.7.0...v0.8.0-beta
[v0.7.0]: https://github.com/gorcon/rcon-cli/compare/v0.6.0...v0.7.0
[v0.6.0]: https://github.com/gorcon/rcon-cli/compare/0.5.0...v0.6.0
[v0.5.0]: https://github.com/gorcon/rcon-cli/compare/v0.4.0...0.5.0
[v0.4.0]: https://github.com/gorcon/rcon-cli/compare/v0.3.0...v0.4.0
[v0.3.0]: https://github.com/gorcon/rcon-cli/compare/v0.2.0...v0.3.0
[v0.2.0]: https://github.com/gorcon/rcon-cli/compare/v0.1.0...v0.2.0
