<div align="center">
  <img src=".github/assets/social-banner.png" alt="rcon-cli Banner" width="100%" />

  # rcon-cli

  **Fast, standalone RCON, Telnet & WebRCON CLI client for game servers**

  [![CI & Release](https://github.com/goover-dev/rcon-cli/actions/workflows/build.yml/badge.svg)](https://github.com/goover-dev/rcon-cli/actions/workflows/build.yml)
  [![GitHub Release](https://img.shields.io/github/v/release/goover-dev/rcon-cli?include_prereleases&label=Version&color=brightgreen&logo=github)](https://github.com/goover-dev/rcon-cli/releases/latest)
  [![Discord](https://img.shields.io/discord/1158000498952126464?label=Discord&logo=discord&logoColor=white)](https://dsc.gg/goover)
  [![License](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
  [![Support](https://img.shields.io/badge/Support-donate.goover.dev-ff69b4?logo=ko-fi&logoColor=white)](https://donate.goover.dev)
</div>

Maintained fork of [`gorcon/rcon-cli`](https://github.com/gorcon/rcon-cli) — a fast, standalone CLI for executing queries on remote [Source dedicated game servers](https://developer.valvesoftware.com/wiki/Source_Dedicated_Server) via [RCON](https://developer.valvesoftware.com/wiki/Source_RCON_Protocol), Telnet, and WebRCON.

## Supported Games
* [7 Days to Die](https://store.steampowered.com/app/251570) (add `-t telnet` to rcon-cli args)
* [ARK: Survival Ascended](https://store.steampowered.com/app/2399830)
* [ARK: Survival Evolved](https://store.steampowered.com/app/346110)
* [Avorion](https://store.steampowered.com/app/445220/Avorion/)
* [Conan Exiles](https://store.steampowered.com/app/440900)
* [Counter-Strike 2 / CS:GO](https://store.steampowered.com/app/730)
* [Exfil](https://store.steampowered.com/app/860020)
* [Factorio](https://factorio.com/)
* [Minecraft](https://www.minecraft.net)
* [Palworld](https://store.steampowered.com/app/1623730/Palworld/)
* [Project Zomboid](https://store.steampowered.com/app/108600)
* [Rust](https://store.steampowered.com/app/252490) (add `+rcon.web 0` to the args when starting the server or add `-t web` to `rcon-cli` args)
* [Team Fortress 2](https://store.steampowered.com/app/440/Team_Fortress_2/)
* [V Rising](https://store.steampowered.com/app/1604030/V_Rising/)

## Installation
Download the binary for your platform (Linux `amd64`/`arm64`/`386`, Windows, macOS, FreeBSD) from the [latest releases](https://github.com/goover-dev/rcon-cli/releases/latest) and verify against `SHA256SUMS`.

See [CHANGELOG.md](CHANGELOG.md) for release details.

### Docker (GHCR)
```bash
docker pull ghcr.io/goover-dev/rcon-cli:latest
```

## Usage
```text
USAGE:
   rcon [options] [commands...]

GLOBAL OPTIONS:
   --address value, -a value    Set host and port to remote server. Example 127.0.0.1:16260 [$RCON_ADDRESS]
   --password value, -p value   Set password to remote server [$RCON_PASSWORD]
   --password-file value        Read RCON password from a file (e.g. /run/secrets/rcon_password) [$RCON_PASSWORD_FILE]
   --type value, -t value       Specify type of connection (default: rcon) [$RCON_TYPE]
   --log value, -l value        Path to the log file. If not specified it is taken from the config [$RCON_LOG]
   --config value, -c value     Path to the configuration file (default: rcon.yaml) [$RCON_CONFIG]
   --env value, -e value        Config environment with server credentials (default: default) [$RCON_ENV]
   --skip, -s                   Skip errors and run next command (default: false)
   --timeout value, -T value    Set dial and execute timeout (default: 10s) [$RCON_TIMEOUT]
   --retry value, -r value      Number of retry attempts on connection or execution failure (default: 0) [$RCON_RETRY]
   --retry-delay value          Delay between retry attempts (default: 2s) [$RCON_RETRY_DELAY]
   --quiet, -q                  Suppress command response output on stdout (default: false)
   --json                       Format command responses as JSON lines (default: false)
   --variables, -V              Print stored variables (with redacted password) and exit (default: false)
   --help, -h                   show help (default: false)
   --version, -v                print the version (default: false)
```

When `-c` is not explicitly passed, `rcon` searches for `rcon.yaml` in `./rcon.yaml`, `~/.config/rcon/rcon.yaml`, `~/rcon.yaml`, the binary directory, and `/etc/rcon.yaml` (Linux/macOS), and continues gracefully if none exists. Both config and log paths support `~` and `$ENV` expansion.

Rcon CLI can be run in two modes - in the mode of a single query and in the mode of reading the input stream

### Single mode
Server address, password and command to server must be specified in flags at startup. Example:  
```bash
./rcon -a 127.0.0.1:16260 -p mypassword command
```

It is possible to send several commands in one request. Example:  
```bash
./rcon -a 127.0.0.1:16260 -p mypassword command "command with several words" 'command "with double quotes"'
```

If commands passed, they sent in a single mode. The response displayed, and the CLI will exit.

### Interactive input stream mode
To run CLI in interactive mode run `rcon` without commands. Example:
```bash
./rcon -a 127.0.0.1:16260 -p mypassword
```

Use `^C` to terminate or type command `:q` to exit.    

### In Docker
```bash
docker run -it --rm ghcr.io/goover-dev/rcon-cli:latest [options] [commands...]
```

You can mount your config file as a volume:
```bash
docker run -it --rm \
      -v /path/to/rcon-local.yaml:/home/rcon/rcon.yaml:ro \
      ghcr.io/goover-dev/rcon-cli:latest -c /home/rcon/rcon.yaml -e default players
```

## Configuration file
For more convenient use, the ability to create the `rcon.yaml` configuration file provided. You can save the host and port of the remote server and its password. If the configuration file exists, and the default block filled in it, then at startup the `-a` and `-p` flags can be omitted. Examples:
```bash
./rcon -a 127.0.0.1:16260 players
./rcon status
./rcon -p mypassword
./rcon
```

Default configuration file name is `rcon.yaml`. File must be saved in yaml format. It is also possible to set the environment name and connection parameters for each server. You can enable logging requests and responses. To do this, you need to define the log variable in the environment blocks. You can do 
this for each server separately and create different log files for them. If the path to the log file not specified, then logging will not be conducted. 
```yaml
default:
  address: "127.0.0.1:16260"
  password: "password"
  log: "rcon-default.log"
zomboid:
  address: "127.0.0.1:16260"
  password: "password"
  log: "rcon-zomboid.log"
rust:
  address: "127.0.0.1:28003"
  password: "password"
7dtd:
  address: "172.19.0.2:8081"
  password: "password"
  type: "telnet"
```

## Args
You can choose the environment at the start:
```bash
./rcon -e rust status
./rcon -e zomboid
```

Set custom config file:
```bash
./rcon -c /path/to/config/file.yaml
```

Use `-l` argument to specify path to log file:
```bash
./rcon -l /path/to/file.log
```

Use `-t` argument to specify the protocol type:
```bash
# 7 Days to Die (multi-word chat message)
./rcon -a 172.19.0.2:8081 -p password -t telnet 'say "Hello World"'

# Rust
./rcon -a 127.0.0.1:28016 -p password -t web status

# Minecraft commands containing negative coordinates or leading dashes (use --)
./rcon -a 127.0.0.1:25575 -p password -- "tp Steve -100 64 -200"
```

Use `--retry` / `--password-file` for reliable scripted execution:
```bash
./rcon -a 127.0.0.1:27015 --password-file /run/secrets/rcon_password --retry 3 --retry-delay 2s status
```

In interactive TTY mode, passwords are read without echoing and arrow keys provide command history (with automatic reconnect on dropped connections).

Use `-T` argument to specify dial and execute timeout:
```bash
./rcon -a 172.19.0.2:8081 -p password -t telnet -T 10s version
```

## Support & Contribute
- **Discord:** [dsc.gg/goover](https://dsc.gg/goover) — community support, questions, and announcements.
- **Issues & PRs:** If you think you have found a bug, open an issue with your operating system, platform, and the game server where the error occurred. See [CONTRIBUTORS.md](CONTRIBUTORS.md) for credits and contribution guidelines.
- **Donate:** [donate.goover.dev](https://donate.goover.dev)

## License
MIT License, see [LICENSE](LICENSE).
