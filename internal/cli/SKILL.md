---
name: runway
description: Build, run, screenshot and read the logs of an iOS, iPadOS, macOS or Mac Catalyst app in an Xcode project with the runway CLI, on a simulator, a physical device or this Mac. Use when asked to build the app, run or launch it, check its console output or logs, look at its screen, list simulators or devices, or confirm that a change works in the running app.
---

# runway

`runway` builds and runs Xcode apps from the terminal, like Xcode's toolbar. It wraps `xcodebuild`, `xcrun simctl` and `xcrun devicectl`, and finds the workspace or project and the scheme by itself.

## Before you start

- Run runway from the folder with the `.xcworkspace`/`.xcodeproj`, or below a folder with a `.runway.toml`.
- `runway config --json` shows the scheme, project, destination and other settings runway will use, and where each comes from. If it can't settle on a scheme, pass `--scheme <name>` or ask the user to run `runway init`.
- Always pass a destination: `--sim` or `--device` for an iOS app, `--mac` for a macOS app, `--mac catalyst` for an iOS app built with Mac Catalyst. Without one, runway may need to ask, and outside a terminal it fails with a list of candidates instead.

## Build

```sh
runway build --sim --quiet
runway build --mac --quiet    # a macOS app
```

`--quiet` shows only errors and the result. `--clean` (on `build` and `run`) cleans the build products first, for a full rebuild when an incremental build looks stale. On success, runway prints the app path and bundle ID. On failure, it exits non-zero with Xcode's error, followed by a `hint:` line for known problems (signing, Developer Mode, missing destination). Read the hint, but fix the cause Xcode reports.

## Run

`runway run` builds, installs and launches the app, then streams its console (`print`, stdout, stderr) **until the app exits or is stopped. Most apps never exit, so always use `--timeout`**, and `--until` when you know what output to wait for:

```sh
runway run --sim --headless --timeout 30s
runway run --sim --headless --until 'Loaded \d+ items' --timeout 60s
runway run --sim --headless --timeout 30s --logs     # also Logger / os_log messages
runway run --sim --headless --timeout 30s --no-build # relaunch the last build
runway run --sim --headless --timeout 30s --env API_URL=http://localhost:8080 -- -FeatureFlag YES
runway run --mac --timeout 30s                       # a macOS app on this Mac
runway run --mac catalyst --timeout 30s              # an iOS app built with Mac Catalyst
```

- `--timeout` starts counting when the app launches, so the build doesn't count. When it expires, runway stops the app and exits 0. If the app exits or crashes first, runway exits with the app's status.
- `--until <regexp>` stops the app and exits 0 as soon as a line of its output matches (stdout, stderr, and with `--logs` the log lines, which start with `log │`). If `--timeout` expires or the app exits before a match, runway exits non-zero, so a failing exit status means "didn't happen". This is the fastest way to check that the app reaches a state: add a `print` or `Logger` line there and wait for it.
- The app is stopped when runway returns. To look at its screen, take the screenshot while it runs (see below).
- Always pass `--headless` with `--sim`, so the simulator window doesn't jump in front of the user's work. It has no effect with `--mac`: a Mac app always opens its windows.
- Running again replaces the copy that is already running.
- Lines starting with `log │` come from the unified log (`--logs`). Everything else is the app's console.
- Arguments after `--` go to the app.

## Screenshots

```sh
runway screenshot                        # booted simulator → screenshot-<date>-<time>.png
runway screenshot -o shots/settings.png  # .png, .jpg, .tiff, .bmp or .gif
```

runway prints the file's path on stdout. Read that image to check the UI. Screenshots work on booted simulators only, not on devices or with `--mac`. The app must be running, so start it in the background first, then take the screenshot once it's ready:

```sh
runway run --sim --headless --timeout 60s > run.log 2>&1 &
sleep 10   # or poll run.log for a line you expect
runway screenshot -o shot.png
```

## Logs

`runway logs` without `--last` streams forever. Use `--last` to read recent messages and return:

```sh
runway logs --last 2m                       # the app's subsystem, booted simulator
runway logs --last 2m --level info --category network
runway logs --last 2m --json                # NDJSON, one message per line
runway logs --last 2m --all                 # everything, not just the app
runway logs --mac --last 2m                 # a macOS app on this Mac
```

On a physical device, recent logs need `sudo log collect`. runway prints the command for the user to run instead. For live device logs, use `runway run --device --logs --timeout 30s`.

## Simulators and devices

```sh
runway simulators --json            # also: --booted, --platform ios, --runtime 27
runway devices --json               # this Mac ("My Mac") and connected, paired devices
```

Pass a name or UDID to `--sim` / `--device` (`--sim "iPhone 18 Pro"`). The "My Mac" row of `runway devices` is chosen with `--mac`, never `--device`. Names match exactly, then ignoring case, then as a unique prefix. If runway prints a list of candidates instead of running, pick one and pass its UDID. Don't guess a different name.

## Freeing disk space

`runway clean --dry-run` lists unused simulators and simulator runtimes and how much space deleting them frees. Show the list to the user. Run `runway clean --yes` only when the user asks you to delete them: it can't be undone, and runtimes take a long time to download again.

## Troubleshooting

- Add `-v` to print every underlying `xcodebuild` / `simctl` / `devicectl` command, ready to run by hand.
- Exit status: 0 on success, the failing tool's or the app's status otherwise, 130 after an interrupt.
- Devices need to be paired, unlocked and in Developer Mode, and builds for devices need a team (`--team` or `team` in `.runway.toml`). Ask the user to fix these. You can't from the terminal.
