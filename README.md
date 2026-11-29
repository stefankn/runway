<img src="docs/logo.svg" alt="runway logo" width="160">

# runway

Build and run Xcode apps from the terminal, the way Xcode's toolbar does.

`runway` is a thin layer over `xcodebuild`, `xcrun simctl` and `xcrun devicectl`. It finds your project and scheme, picks a simulator, device or this Mac, builds, installs and launches the app, and streams its console output until you press Ctrl-C.

```sh
runway run --sim              # like ⌘R on a simulator
runway run --device           # same, on the first connected iPhone or iPad
runway run --mac              # same, for a macOS app on this Mac
```

## Requirements

- A Mac with Apple silicon
- Xcode 27.2 or later
- Physical devices running iOS 17 or later, paired with Developer Mode turned on
- Optional: [xcbeautify](https://github.com/cpisciotta/xcbeautify), which `runway` uses to format build output when it's installed

## Installation

With Homebrew:

```sh
brew install stefankn/tap/runway
```

This also installs shell completions for zsh, bash and fish. Update with `brew upgrade runway`.

Homebrew has an unrelated package that is also called `runway`, so always use the full name `stefankn/tap/runway` to install, and don't install both.

From source, with Go 1.27.1 or later:

```sh
go install github.com/stefankn/runway/cmd/runway@latest
```

Or clone the repository and run `just build`, which writes the binary to `bin/runway`.

## Quick start

From the folder that holds your `.xcworkspace` or `.xcodeproj`:

```sh
runway init        # save the detected workspace/project and scheme to .runway.toml
runway simulators  # see which simulators are available
runway run --sim "iPhone 18 Pro"
```

## Commands

| Command | What it does |
|---|---|
| `runway run` | Build, install and launch the app, then stream its console until it exits or you press Ctrl-C |
| `runway logs` | Stream the app's unified log (`Logger`, `os_log`) from a simulator or this Mac |
| `runway screenshot` | Save a screenshot of a simulator's screen |
| `runway build` | Build the app for a simulator, device or this Mac |
| `runway simulators` | List available simulators |
| `runway devices` | List this Mac and connected, paired physical devices |
| `runway clean` | Delete unused simulators and simulator runtimes to free disk space |
| `runway init` | Write a `.runway.toml` for the project in this folder |
| `runway config` | Show the settings runway would use and where each one comes from |
| `runway skill` | Print or install the Agent Skill that teaches AI coding agents to use runway |
| `runway version` | Print the version, commit and build date |
| `runway completion` | Generate shell completions (zsh, bash, fish, powershell) |

Run `runway <command> --help` to see all flags and examples.

### Choosing a destination

`build`, `run` and `logs` accept the flags below. `screenshot` accepts `--sim` only.

- `--sim [name|UDID]`: a simulator. With no value, runway uses the configured default, or else an iPhone on the newest iOS runtime.
- `--device [name|UDID]`: a physical device. With no value, runway uses the first connected device, preferring a wired connection over the network.
- `--mac`: this Mac ("My Mac"), for a macOS app. `--mac catalyst` builds and runs an iOS app with Mac Catalyst.
- `--destination <value>`: passed straight to `xcodebuild -destination`.

Names match exactly first, then ignoring case, then as a unique prefix. If a name matches more than one simulator or device, or you don't specify a destination at all, runway shows a picker when it runs in a terminal. Otherwise it lists the candidates and their UDIDs.

### run

```sh
runway run --sim
runway run --sim "iPhone 18 Pro" --env API_URL=http://localhost:8080
runway run --device "iPhone 13"
runway run --mac                              # a macOS app; --mac catalyst for Mac Catalyst
runway run --no-build -- -FeatureFlag YES     # arguments after -- go to the app
runway run --sim --logs                       # also show Logger / os_log messages
runway run --sim --timeout 30s                # stop the app after 30 seconds
runway run --sim --until 'Loaded \d+ items'    # stop once the output matches
```

The app's `print()`, stdout and stderr appear live. Ctrl-C stops the app, just like Xcode's Stop button. Running again replaces the copy that is already running. Use `--headless` to keep the simulator window in the background.

`--timeout` stops the app once it has run for the given time and exits with status 0, which is useful in scripts and for AI agents. The time starts when the app launches, so the build doesn't count. If the app exits first, runway exits with the app's status.

`--until <regexp>` stops the app and exits with status 0 as soon as a line of its output matches: stdout, stderr, and with `--logs` the log lines (matched as shown, including the `log │` prefix). Combine it with `--timeout`: if the time runs out first, runway exits with status 1, and if the app exits first, with the app's status (or 1 if that was 0). A script or agent can then check that the app reached a given state.

`Logger` and `os_log` messages go to the unified log, not to stdout, so `run` doesn't show them by default. Add `--logs` to see them in the same terminal, each prefixed with `log │`. On a device, `--logs` sets `OS_ACTIVITY_DT_MODE=1` for the app instead, which makes it copy those messages (info and above) to its console (see [docs/device-logs.md](docs/device-logs.md)).

On the Mac (`--mac`), runway starts the built app's executable directly, as Xcode does, so the app's exit status becomes runway's. The app inherits runway's environment, plus `--env` and `NSUnbufferedIO=YES`, which makes `print()` output arrive line by line. Running again quits the copy of that build that is already running. `--headless` has no effect: a Mac app opens its own windows.

### logs

```sh
runway logs                              # the booted simulator, filtered to the app's subsystem
runway logs --level info --category network
runway logs --all                        # everything, with process names
runway logs --process MyWidget           # only one process
runway logs --predicate 'messageType == error'
runway logs --last 10m                   # recent messages instead of a live stream
runway logs --mac                        # this Mac (also with --last)
runway logs --device --last 5m           # devices can only show recent messages
runway logs --archive device.logarchive  # a log archive collected earlier
```

By default `logs` shows messages whose subsystem is `log_subsystem` from the configuration, or else the app's bundle ID. Without `--sim` or `--device` it uses the booted simulator when exactly one is booted. `--level` sets the lowest level shown (`default`, `info` or `debug`, the default, which shows everything), and `--category` and `--process` narrow the output further. `--process` can't be combined with `--all` or `--predicate`. `--json` prints the log tool's NDJSON unchanged.

Physical devices can't stream their log to the command line. For live messages from a device, use `runway run --device --logs`. For recent ones, `logs --device --last 5m` uses `log collect`, which needs root for a device: runway prints the `sudo log collect` command to run, and you can then read the result with `runway logs --archive`. Details are in [docs/device-logs.md](docs/device-logs.md).

### build

```sh
runway build --sim
runway build --device --team ABCDE12345
runway build --mac
runway build --mac --clean                    # clean the build products first, rebuild everything
runway build -- -showBuildTimingSummary       # arguments after -- go to xcodebuild
```

When the build succeeds, runway prints the app path and bundle ID. Use `--raw` to skip xcbeautify, or `--quiet` to see only errors and the result. `--clean` (also on `run`) runs xcodebuild's clean action before the build.

After a Mac build (native or Mac Catalyst), runway updates the app bundle's modification date and re-registers it with LaunchServices (`lsregister -f`). Without that, a changed app icon or Info.plist can go unnoticed: an incremental build leaves the `.app` folder's date alone, so the Dock and Finder keep showing what they cached for the first build, such as the generic icon if the app had no icon then. For common failures, such as signing, Developer Mode or a missing destination, runway prints a hint after Xcode's own error.

### screenshot

```sh
runway screenshot                                   # the booted simulator
runway screenshot --sim "iPhone 18 Pro" -o shots/home.png
```

Saves a screenshot of a booted simulator and prints the file's path. Without `--sim`, runway uses the configured simulator, or else the booted one if exactly one is booted. Without `-o`, the file is `screenshot-<date>-<time>.png` in the current folder. The extension picks the format: `.png`, `.jpg`, `.tiff`, `.bmp` or `.gif`. Physical devices and the Mac aren't supported.

### simulators and devices

```sh
runway simulators --booted
runway simulators --platform ios --runtime 27
runway devices --all       # include unpaired and unavailable devices
```

Both commands accept `--json`, which prints runway's own JSON instead of a table. The UDIDs they print work with `--sim`, `--device` and `xcodebuild -destination`. `devices` lists this Mac first, as "My Mac" with connection `local`. Choose it with `--mac`, not `--device`.

### clean

```sh
runway clean                    # list what it would delete, then ask
runway clean --dry-run          # only list
runway clean --older-than 30d   # treat simulators unused for 30 days as stale (default 90d)
runway clean --no-runtimes      # keep all runtimes, only delete simulators
runway clean --yes              # delete without asking, e.g. in a script
```

Simulator runtimes take 4 to 8 GB each, and simulators a few GB more. `clean` lists what it would delete, with each item's size, when it was last used and why it can go, and asks before it deletes anything:

```
KIND       NAME                            SIZE    LAST USED   REASON
runtime    iOS 27.0 (24A1234)              8.0 GB  2026-08-01  replaced by iOS 27.2
runtime    iOS 27.2 (24B5678, iPhone19-4)  8.0 GB  never       device-specific, never used
simulator  iPad Pro 11-inch (M5)           1.2 GB  2026-05-14  not used for 90 days

Total: 17 GB in 2 runtimes and 1 simulator
```

It deletes simulators that are unavailable because their runtime is gone, simulators not used for `--older-than`, runtimes replaced by a newer version or build, device-specific runtimes not used for `--older-than`, and unusable runtimes. Never-used simulators only go together with their runtime, so the default simulators Xcode creates stay.

It never deletes a booted simulator, a runtime that a remaining simulator uses, the runtime builds the selected Xcode uses, or the newest runtime of each platform. Deleted runtimes can be downloaded again in Xcode (Settings › Components) or with `xcodebuild -downloadPlatform`.

Without a terminal, `clean` only lists unless you pass `--yes`. `--json` prints the list as JSON.

## AI coding agents

runway works well for AI coding agents such as Claude Code: it never prompts when it isn't run in a terminal, turns colour off, has JSON output for the commands an agent reads, and passes on exit codes. `runway skill` prints an Agent Skill (`SKILL.md`) that tells an agent how to use it, for example to always pass `--timeout` and `--headless` to `run`, and to use `--until` and `screenshot` to check its work.

```sh
runway skill install            # for Claude Code, in ~/.claude/skills (all projects)
runway skill install --project  # in .claude/skills of this project, to commit and share
runway skill > runway.md        # or paste it into CLAUDE.md / AGENTS.md
```

The skill ships inside the binary, so it matches the installed version. After upgrading runway, run `runway skill install --force` to update it.

## Configuration

Settings are resolved in this order, highest priority first:

1. Command-line flags
2. `RUNWAY_*` environment variables, e.g. `RUNWAY_SCHEME`
3. `.runway.toml` in the current folder or the nearest parent folder
4. Auto-detection (workspace or project, scheme)
5. Built-in defaults

Example `.runway.toml`:

```toml
scheme        = "MyApp"
workspace     = "MyApp.xcworkspace"   # or: project = "MyApp.xcodeproj"
configuration = "Debug"
team          = "ABCDE12345"          # DEVELOPMENT_TEAM
destination   = "sim:iPhone 18 Pro"   # or "device:<name or UDID>", "device" for the first connected one, "mac" or "mac:catalyst"
derived_data  = ".build/runway"       # the default; relative to the file
log_subsystem = "com.example.MyApp"   # for logs and run --logs; defaults to the bundle ID
```

Run `runway config` to see the resolved value of each setting and where it came from (`--json` for JSON, `--no-detect` to skip running `xcodebuild -list`). `runway init --force` overwrites an existing `.runway.toml`. If you use the default derived data folder, add `.build/` to your `.gitignore`.

## Troubleshooting

Add `-v` / `--verbose` to any command to print every underlying `xcodebuild`, `simctl` or `devicectl` command before it runs. The commands are quoted, so you can copy one and run it yourself.

Colour is on only in a terminal. Set `NO_COLOR` (or `TERM=dumb`) to turn it off there too.

runway exits with the status of the failed tool, or of the app when it stops during `run`. After Ctrl-C it exits with 130.

## Development

```sh
just build    # build bin/runway
just test     # unit tests (no Xcode needed)
just ci       # everything CI checks: tidy, formatting, vet, staticcheck, tests
```

To release, check the packaging with `just release-check` (a local GoReleaser dry run into `dist/`), and then run `just release 0.2.0`. After its checks and a confirmation, it pushes the `v0.2.0` tag. GitHub Actions then publishes the release and updates the Homebrew cask in [stefankn/homebrew-tap](https://github.com/stefankn/homebrew-tap).

`docs/xcode-notes.md` records what has been verified about Xcode 27.2's tools.

## License

MIT. See [LICENSE](LICENSE).
