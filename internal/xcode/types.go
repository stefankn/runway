package xcode

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Simulator is an available simulator, as reported by simctl.
type Simulator struct {
	UDID      string `json:"udid"`
	Name      string `json:"name"`
	State     string `json:"state"`     // "Booted", "Shutdown", …
	Runtime   string `json:"runtime"`   // "iOS 27.2"
	RuntimeID string `json:"runtimeId"` // "com.apple.CoreSimulator.SimRuntime.iOS-27-2"
	OSVersion string `json:"osVersion"` // "27.2"
	Platform  string `json:"platform"`  // "iOS", "watchOS", "tvOS", "visionOS"
}

// Booted reports whether the simulator is running.
func (s Simulator) Booted() bool { return s.State == "Booted" }

// Device connection kinds.
const (
	ConnectionWired       = "wired"
	ConnectionNetwork     = "network"
	ConnectionUnavailable = "unavailable"
	ConnectionLocal       = "local" // the Mac runway runs on (see ThisMac)
)

// Device is a physical device known to CoreDevice, as reported by devicectl,
// or the Mac runway runs on (ThisMac).
type Device struct {
	UDID          string `json:"udid"` // usable with xcodebuild -destination id=…
	Name          string `json:"name"`
	Model         string `json:"model"`     // marketing name, or product type such as "iPhone14,4"
	OSVersion     string `json:"osVersion"` // empty if unknown
	Platform      string `json:"platform"`
	Connection    string `json:"connection"` // ConnectionWired, ConnectionNetwork or ConnectionUnavailable
	Paired        bool   `json:"paired"`
	DeveloperMode bool   `json:"developerMode"`
}

// Available reports whether runway can currently install to the device.
func (d Device) Available() bool { return d.Paired && d.Connection != ConnectionUnavailable }

// CompareVersions compares dotted version strings numerically
// ("27.10" > "27.2"; missing components count as 0). It returns -1, 0 or 1.
func CompareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		if c := compareComponent(component(as, i), component(bs, i)); c != 0 {
			return c
		}
	}
	return 0
}

// MatchesVersion reports whether version starts with all components of
// prefix: "27.2.1" matches "27" and "27.2", but "27.20" does not match "27.2".
func MatchesVersion(version, prefix string) bool {
	vs := strings.Split(version, ".")
	for i, p := range strings.Split(prefix, ".") {
		if compareComponent(component(vs, i), p) != 0 {
			return false
		}
	}
	return true
}

func component(parts []string, i int) string {
	if i < len(parts) && parts[i] != "" {
		return parts[i]
	}
	return "0"
}

func compareComponent(a, b string) int {
	an, aerr := strconv.Atoi(a)
	bn, berr := strconv.Atoi(b)
	if aerr == nil && berr == nil {
		return cmp.Compare(an, bn)
	}
	return strings.Compare(a, b)
}

var platformOrder = []string{"iOS", "watchOS", "tvOS", "visionOS"}

func platformRank(p string) int {
	if i := slices.Index(platformOrder, p); i >= 0 {
		return i
	}
	return len(platformOrder)
}

// SortSimulators orders simulators by platform (iOS, watchOS, tvOS, visionOS,
// then others), newest OS first, then name.
func SortSimulators(sims []Simulator) {
	slices.SortStableFunc(sims, func(a, b Simulator) int {
		return cmp.Or(
			cmp.Compare(platformRank(a.Platform), platformRank(b.Platform)),
			strings.Compare(a.Platform, b.Platform),
			CompareVersions(b.OSVersion, a.OSVersion),
			strings.Compare(a.Name, b.Name),
			strings.Compare(a.UDID, b.UDID),
		)
	})
}

var connectionOrder = []string{ConnectionWired, ConnectionNetwork, ConnectionUnavailable}

// SortDevices orders devices available first, wired before network, then by name.
func SortDevices(devs []Device) {
	avail := func(d Device) int {
		if d.Available() {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(devs, func(a, b Device) int {
		return cmp.Or(
			cmp.Compare(avail(a), avail(b)),
			cmp.Compare(slices.Index(connectionOrder, a.Connection), slices.Index(connectionOrder, b.Connection)),
			strings.Compare(a.Name, b.Name),
			strings.Compare(a.UDID, b.UDID),
		)
	})
}

// ContainerKind says whether a Container is a workspace or a project.
type ContainerKind string

// Container kinds.
const (
	Workspace ContainerKind = "workspace"
	Project   ContainerKind = "project"
)

// Container is the .xcworkspace or .xcodeproj that xcodebuild builds from.
type Container struct {
	Kind ContainerKind `json:"kind"`
	Path string        `json:"path"`
}

// Args returns the xcodebuild arguments that select the container.
func (c Container) Args() []string {
	return []string{"-" + string(c.Kind), c.Path}
}

// ProjectInfo is what `xcodebuild -list` reports about a container.
// Targets and Configurations are only reported for projects.
type ProjectInfo struct {
	Name           string   `json:"name"`
	Schemes        []string `json:"schemes"`
	Targets        []string `json:"targets,omitempty"`
	Configurations []string `json:"configurations,omitempty"`
}

// SimulatorDestination returns the xcodebuild -destination value for a
// simulator, e.g. "platform=iOS Simulator,id=<UDID>".
func SimulatorDestination(s Simulator) string {
	return "platform=" + s.Platform + " Simulator,id=" + s.UDID
}

// DeviceDestination returns the xcodebuild -destination value for a physical
// device, e.g. "platform=iOS,id=<UDID>".
func DeviceDestination(d Device) string {
	return "platform=" + normalizePlatform(d.Platform) + ",id=" + d.UDID
}

// LogEntry is one unified logging (Logger / os_log) message.
type LogEntry struct {
	Time      time.Time `json:"time"`
	Level     string    `json:"level"` // LevelDebug … LevelFault
	Subsystem string    `json:"subsystem,omitempty"`
	Category  string    `json:"category,omitempty"`
	Process   string    `json:"process"` // executable name
	PID       int       `json:"pid"`
	Message   string    `json:"message"`
}

// Log levels, from least to most severe.
const (
	LevelDebug   = "debug"
	LevelInfo    = "info"
	LevelDefault = "default" // Logger.notice / Logger.log
	LevelError   = "error"
	LevelFault   = "fault"
)
