package xcode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"
)

// SimDevice is a simulator with the details `runway clean` needs. Unlike
// Simulator, it also describes simulators whose runtime is gone.
type SimDevice struct {
	UDID      string    `json:"udid"`
	Name      string    `json:"name"`
	State     string    `json:"state"`
	RuntimeID string    `json:"runtimeId"`
	Available bool      `json:"available"`
	LastUsed  time.Time `json:"lastUsed"`  // zero if never used
	SizeBytes int64     `json:"sizeBytes"` // data and logs
}

// Booted reports whether the simulator is running.
func (d SimDevice) Booted() bool { return d.State == "Booted" }

// RuntimeImage is an installed simulator runtime disk image, as reported by
// `simctl runtime list`.
type RuntimeImage struct {
	ID        string    `json:"id"`                // image UUID, for `simctl runtime delete`
	RuntimeID string    `json:"runtimeId"`         // "com.apple.CoreSimulator.SimRuntime.iOS-27-2"
	Platform  string    `json:"platform"`          // "iOS", "tvOS", …
	Version   string    `json:"version"`           // "27.2"
	Build     string    `json:"build"`             // "24B8117"
	Variant   string    `json:"variant,omitempty"` // device-specific runtimes: "iPhone19-4"
	SizeBytes int64     `json:"sizeBytes"`
	Deletable bool      `json:"deletable"`
	State     string    `json:"state"`    // "Ready", …
	LastUsed  time.Time `json:"lastUsed"` // zero if never used
}

// Name returns a display name such as "iOS 27.2 (24B8117)", with the device
// variant for device-specific runtimes.
func (r RuntimeImage) Name() string {
	name := r.Platform + " " + r.Version + " (" + r.Build
	if r.Variant != "" {
		name += ", " + r.Variant
	}
	return name + ")"
}

// SimInventory is everything simctl reports about simulators and runtimes.
type SimInventory struct {
	Simulators   []SimDevice
	Runtimes     []RuntimeImage
	ChosenBuilds []string // runtime builds Xcode uses for its SDKs (`simctl runtime match list`)
}

// ListSimulatorInventory returns all simulators (also unavailable ones), the
// installed runtime images, and the runtime builds the selected Xcode uses.
func (c *Client) ListSimulatorInventory(ctx context.Context) (SimInventory, error) {
	queries := []struct {
		what string
		args []string
	}{
		{"simulators", []string{"simctl", "list", "devices", "-j"}},
		{"simulator runtimes", []string{"simctl", "list", "runtimes", "-j"}},
		{"simulator runtime images", []string{"simctl", "runtime", "list", "-j"}},
		{"simulator runtime matches", []string{"simctl", "runtime", "match", "list", "-j"}},
	}
	outs := make([][]byte, len(queries))
	for i, q := range queries {
		out, err := c.r.Output(ctx, xcrun(q.args...))
		if err != nil {
			return SimInventory{}, fmt.Errorf("listing %s: %w", q.what, err)
		}
		outs[i] = out
	}
	return parseSimInventory(outs[0], outs[1], outs[2], outs[3])
}

// Output of `simctl runtime list -j`, keyed by image UUID.
type rawRuntimeImages map[string]struct {
	Identifier        string `json:"identifier"`
	RuntimeIdentifier string `json:"runtimeIdentifier"`
	Version           string `json:"version"`
	Build             string `json:"build"`
	SizeBytes         int64  `json:"sizeBytes"`
	Deletable         bool   `json:"deletable"`
	State             string `json:"state"`
}

// Output of `simctl runtime match list -j`, keyed by SDK.
type rawRuntimeMatches map[string]struct {
	ChosenRuntimeBuild string `json:"chosenRuntimeBuild"`
}

func parseSimInventory(devicesJSON, runtimesJSON, imagesJSON, matchJSON []byte) (SimInventory, error) {
	var devs rawSimDevices
	if err := json.Unmarshal(devicesJSON, &devs); err != nil {
		return SimInventory{}, fmt.Errorf("parsing simctl devices JSON: %w", err)
	}
	var rts rawRuntimes
	if err := json.Unmarshal(runtimesJSON, &rts); err != nil {
		return SimInventory{}, fmt.Errorf("parsing simctl runtimes JSON: %w", err)
	}
	var imgs rawRuntimeImages
	if err := json.Unmarshal(imagesJSON, &imgs); err != nil {
		return SimInventory{}, fmt.Errorf("parsing simctl runtime list JSON: %w", err)
	}
	var matches rawRuntimeMatches
	if err := json.Unmarshal(matchJSON, &matches); err != nil {
		return SimInventory{}, fmt.Errorf("parsing simctl runtime match JSON: %w", err)
	}

	lastUsed := map[string]time.Time{}
	for _, rt := range rts.Runtimes {
		lastUsed[rt.Identifier] = latestTime(slices.Collect(maps.Values(rt.LastUsage)))
	}

	inv := SimInventory{Simulators: []SimDevice{}, Runtimes: []RuntimeImage{}, ChosenBuilds: []string{}}
	for _, id := range slices.Sorted(maps.Keys(devs.Devices)) {
		for _, d := range devs.Devices[id] {
			inv.Simulators = append(inv.Simulators, SimDevice{
				UDID:      d.UDID,
				Name:      d.Name,
				State:     d.State,
				RuntimeID: id,
				Available: d.IsAvailable,
				LastUsed:  latestTime([]string{d.LastUsedAt}),
				SizeBytes: d.DataPathSize + d.LogPathSize,
			})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(imgs)) {
		img := imgs[key]
		parts := splitRuntimeID(img.RuntimeIdentifier)
		inv.Runtimes = append(inv.Runtimes, RuntimeImage{
			ID:        img.Identifier,
			RuntimeID: img.RuntimeIdentifier,
			Platform:  parts.platform,
			Version:   img.Version,
			Build:     img.Build,
			Variant:   parts.variant,
			SizeBytes: img.SizeBytes,
			Deletable: img.Deletable,
			State:     img.State,
			LastUsed:  lastUsed[img.RuntimeIdentifier],
		})
	}
	for _, key := range slices.Sorted(maps.Keys(matches)) {
		if b := matches[key].ChosenRuntimeBuild; b != "" && !slices.Contains(inv.ChosenBuilds, b) {
			inv.ChosenBuilds = append(inv.ChosenBuilds, b)
		}
	}
	return inv, nil
}

// latestTime returns the latest of RFC 3339 timestamps. simctl reports
// "0001-01-01T00:00:00Z" for never, which parses to the zero time, as do
// missing and malformed values.
func latestTime(values []string) time.Time {
	var latest time.Time
	for _, v := range values {
		if t, err := time.Parse(time.RFC3339, v); err == nil && t.After(latest) {
			latest = t
		}
	}
	return latest
}

// SimDelete deletes simulators, with their data. Output streams to w and errW.
func (c *Client) SimDelete(ctx context.Context, udids []string, w, errW io.Writer) error {
	cmd := xcrun(append([]string{"simctl", "delete"}, udids...)...)
	cmd.Stdout, cmd.Stderr = w, errW
	if err := c.r.Run(ctx, cmd); err != nil {
		return fmt.Errorf("deleting simulators: %w", err)
	}
	return nil
}

// SimRuntimeDelete deletes a simulator runtime image by its UUID (RuntimeImage.ID).
// simctl shuts down booted simulators on it first. Output streams to w and errW.
func (c *Client) SimRuntimeDelete(ctx context.Context, id string, w, errW io.Writer) error {
	cmd := xcrun("simctl", "runtime", "delete", id)
	cmd.Stdout, cmd.Stderr = w, errW
	if err := c.r.Run(ctx, cmd); err != nil {
		return fmt.Errorf("deleting runtime: %w", err)
	}
	return nil
}
