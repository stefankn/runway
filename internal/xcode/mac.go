package xcode

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// lsregister is LaunchServices' registration tool. It isn't on PATH.
const lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"

// MacName is how runway (like Xcode) names the Mac it runs on.
const MacName = "My Mac"

// ThisMac describes the Mac runway runs on, as a Device with platform
// "macOS" and connection ConnectionLocal. Its UDID is the one xcodebuild
// lists for "My Mac" (system_profiler's provisioning_UDID).
func (c *Client) ThisMac(ctx context.Context) (Device, error) {
	out, err := c.r.Output(ctx, Cmd{Name: "system_profiler", Args: []string{"-json", "SPHardwareDataType", "SPSoftwareDataType"}})
	if err != nil {
		return Device{}, fmt.Errorf("reading this Mac's details: %w", err)
	}
	return parseThisMac(out)
}

// Output of `system_profiler -json SPHardwareDataType SPSoftwareDataType`.
// Only the fields runway uses.
type rawSystemProfile struct {
	Hardware []struct {
		MachineName      string `json:"machine_name"`  // "MacBook Pro"
		MachineModel     string `json:"machine_model"` // "MacBookPro18,3"
		ProvisioningUDID string `json:"provisioning_UDID"`
	} `json:"SPHardwareDataType"`
	Software []struct {
		OSVersion string `json:"os_version"` // "macOS 27.2.1 (26B131)"
	} `json:"SPSoftwareDataType"`
}

func parseThisMac(data []byte) (Device, error) {
	var raw rawSystemProfile
	if err := json.Unmarshal(data, &raw); err != nil {
		return Device{}, fmt.Errorf("parsing system_profiler JSON: %w", err)
	}
	if len(raw.Hardware) == 0 || raw.Hardware[0].ProvisioningUDID == "" {
		return Device{}, fmt.Errorf("system_profiler reported no provisioning UDID for this Mac")
	}
	hw := raw.Hardware[0]
	d := Device{
		UDID:          hw.ProvisioningUDID,
		Name:          MacName,
		Model:         firstNonEmpty(hw.MachineName, hw.MachineModel),
		Platform:      "macOS",
		Connection:    ConnectionLocal,
		Paired:        true,
		DeveloperMode: true,
	}
	if len(raw.Software) > 0 {
		d.OSVersion = macOSVersion(raw.Software[0].OSVersion)
	}
	return d, nil
}

// macOSVersion turns "macOS 27.2.1 (26B131)" into "27.2.1".
func macOSVersion(s string) string {
	for _, f := range strings.Fields(s) {
		if f != "" && f[0] >= '0' && f[0] <= '9' {
			return f
		}
	}
	return ""
}

// MacDestination returns the xcodebuild -destination value for this Mac:
// "platform=macOS,id=<UDID>", or with catalyst a Mac Catalyst build of an iOS
// app, "platform=macOS,variant=Mac Catalyst,id=<UDID>". The variant must be
// explicit: for a scheme that supports both, xcodebuild otherwise picks one.
func MacDestination(m Device, catalyst bool) string {
	if catalyst {
		return "platform=macOS,variant=Mac Catalyst,id=" + m.UDID
	}
	return "platform=macOS,id=" + m.UDID
}

// MacLaunch starts a built Mac app's executable directly, as a child of
// runway, so its stdout and stderr stream to cio and its exit status is the
// process's. args are passed to the app and env entries ("KEY=VALUE") are
// added to its environment. NSUnbufferedIO=YES makes Foundation turn off
// stdout buffering, so print() output arrives line by line on a pipe (as in
// Xcode). Cancelling ctx interrupts the app (see ExecRunner).
func (c *Client) MacLaunch(ctx context.Context, app AppProduct, args, env []string, cio ConsoleIO) (Process, error) {
	cmd := Cmd{Name: app.ExecutablePath, Args: args, Env: append([]string{"NSUnbufferedIO=YES"}, env...)}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = cio.Stdin, cio.Stdout, cio.Stderr
	p, err := c.r.Start(ctx, cmd)
	if err != nil {
		return nil, fmt.Errorf("launching app: %w", err)
	}
	return p, nil
}

// RefreshMacApp makes macOS re-read a freshly built Mac app bundle. An
// incremental build rewrites the files inside the .app but leaves the bundle
// directory's modification date alone, and LaunchServices and the icon cache
// key their records on that date. A bundle first built before it had an icon
// then keeps the generic icon in the Dock and Finder. RefreshMacApp sets the
// bundle's modification date to now (as `touch` would) and runs
// `lsregister -f`, which updates the registration even if the date is
// unchanged.
func (c *Client) RefreshMacApp(ctx context.Context, appPath string) error {
	now := time.Now()
	if err := os.Chtimes(appPath, now, now); err != nil {
		return fmt.Errorf("updating the app's modification date: %w", err)
	}
	if _, err := c.r.Output(ctx, Cmd{Name: lsregister, Args: []string{"-f", appPath}}); err != nil {
		return fmt.Errorf("registering the app with LaunchServices: %w", err)
	}
	return nil
}

// MacAppPIDs returns the PIDs of running copies of the Mac app whose
// executable is executablePath. Only that exact build matches, not an
// installed copy of the same app elsewhere.
func (c *Client) MacAppPIDs(ctx context.Context, executablePath string) []int {
	out, err := c.r.Output(ctx, Cmd{Name: "pgrep", Args: []string{"-f", "^" + regexp.QuoteMeta(executablePath) + "( |$)"}})
	if err != nil {
		return nil // exit status 1: no match
	}
	return parsePIDs(out)
}

// MacTerminate asks a process on this Mac to quit (SIGTERM).
func (c *Client) MacTerminate(ctx context.Context, pid int) error {
	if _, err := c.r.Output(ctx, Cmd{Name: "kill", Args: []string{"-TERM", strconv.Itoa(pid)}}); err != nil {
		return fmt.Errorf("stopping app: %w", err)
	}
	return nil
}

// parsePIDs parses pgrep's output: one PID per line.
func parsePIDs(out []byte) []int {
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		if pid, err := strconv.Atoi(f); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	return pids
}
