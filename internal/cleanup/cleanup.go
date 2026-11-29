// Package cleanup decides which simulators and simulator runtimes
// `runway clean` deletes. It only plans: internal/xcode does the deleting.
package cleanup

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/stefankn/runway/internal/xcode"
)

// Kind is what an Item deletes.
type Kind string

// Item kinds.
const (
	Simulator Kind = "simulator"
	Runtime   Kind = "runtime"
)

// Item is one simulator or runtime image to delete.
type Item struct {
	Kind      Kind      `json:"kind"`
	ID        string    `json:"id"` // simulator UDID or runtime image UUID
	Name      string    `json:"name"`
	SizeBytes int64     `json:"sizeBytes"`
	LastUsed  time.Time `json:"lastUsed,omitzero"` // zero if never used
	Reason    string    `json:"reason"`
}

// Options control what Plan deletes.
type Options struct {
	Now       time.Time
	OlderThan time.Duration // simulators (and device-specific runtimes) not used for this long are stale
	Runtimes  bool          // also delete runtimes
}

// DefaultOlderThan is how long a simulator can go unused before it is stale.
const DefaultOlderThan = 90 * 24 * time.Hour

// Plan returns what to delete: runtimes first, then simulators.
//
// A simulator is deleted when it is unavailable (its runtime is gone), when it
// hasn't been used for opts.OlderThan, or when its runtime is deleted. Booted
// simulators are never deleted, and a never-used simulator only goes with its
// runtime, so Xcode's default simulators on current runtimes stay.
//
// A runtime image is deleted when simctl says it is deletable, it is not
// protected (the build Xcode chose for an SDK, or the newest general-purpose
// runtime of its platform), no simulator that stays needs it, and it is
// unusable, replaced by a newer runtime, or a device-specific runtime that
// hasn't been used for opts.OlderThan.
func Plan(inv xcode.SimInventory, opts Options) []Item {
	cutoff := opts.Now.Add(-opts.OlderThan)
	stale := map[string]string{} // UDID → reason
	for _, s := range inv.Simulators {
		switch {
		case s.Booted():
		case !s.Available:
			stale[s.UDID] = "unavailable: its runtime is missing"
		case !s.LastUsed.IsZero() && s.LastUsed.Before(cutoff):
			stale[s.UDID] = notUsedFor(opts.Now, s.LastUsed)
		}
	}

	var items []Item
	if opts.Runtimes {
		items = planRuntimes(inv, opts, cutoff, stale)
	}

	var sims []Item
	for _, s := range inv.Simulators {
		if reason, ok := stale[s.UDID]; ok {
			sims = append(sims, Item{Kind: Simulator, ID: s.UDID, Name: s.Name, SizeBytes: s.SizeBytes, LastUsed: s.LastUsed, Reason: reason})
		}
	}
	slices.SortStableFunc(sims, func(a, b Item) int { return cmp.Compare(a.Name, b.Name) })
	return append(items, sims...)
}

// planRuntimes returns the runtime images to delete, adding the simulators
// that go with them to stale.
func planRuntimes(inv xcode.SimInventory, opts Options, cutoff time.Time, stale map[string]string) []Item {
	protected := protectedRuntimes(inv)
	// newest maps a platform to its protected general-purpose runtime.
	newest := map[string]xcode.RuntimeImage{}
	for _, r := range inv.Runtimes {
		if protected[r.ID] && r.Variant == "" {
			if n, ok := newest[r.Platform]; !ok || xcode.CompareVersions(r.Version, n.Version) > 0 {
				newest[r.Platform] = r
			}
		}
	}

	var items []Item
	deleted := map[string]bool{} // image ID
	for _, r := range sortedRuntimes(inv.Runtimes) {
		if !r.Deletable || protected[r.ID] {
			continue
		}
		reason := ""
		n, hasNewest := newest[r.Platform]
		switch build := replacement(inv.Runtimes, r, protected); {
		case r.State != "Ready":
			reason = "unusable"
			if !strings.EqualFold(r.State, "unusable") {
				reason += " (state " + cmp.Or(r.State, "unknown") + ")"
			}
		case build != "":
			reason = "replaced by build " + build
		case r.Variant == "" && hasNewest && xcode.CompareVersions(r.Version, n.Version) < 0:
			reason = "replaced by " + n.Platform + " " + n.Version
		case r.Variant != "" && r.LastUsed.IsZero():
			reason = "device-specific, never used"
		case r.Variant != "" && r.LastUsed.Before(cutoff):
			reason = "device-specific, " + notUsedFor(opts.Now, r.LastUsed)
		default:
			continue
		}

		// The simulators on this runtime lose it unless another image of the
		// same runtime stays.
		var users []xcode.SimDevice
		if !sharesRuntime(inv.Runtimes, r, deleted) {
			for _, s := range inv.Simulators {
				if s.RuntimeID == r.RuntimeID {
					users = append(users, s)
				}
			}
		}
		if slices.ContainsFunc(users, func(s xcode.SimDevice) bool {
			_, isStale := stale[s.UDID]
			return s.Booted() || (!isStale && !s.LastUsed.IsZero())
		}) {
			continue // a simulator that stays needs it
		}
		if n := len(users); n > 0 {
			reason += fmt.Sprintf(", %d unused %s", n, plural(n, "simulator", "simulators"))
		}
		for _, s := range users {
			if _, ok := stale[s.UDID]; !ok {
				stale[s.UDID] = "its runtime " + r.Platform + " " + r.Version + " is deleted"
			}
		}
		deleted[r.ID] = true
		items = append(items, Item{Kind: Runtime, ID: r.ID, Name: r.Name(), SizeBytes: r.SizeBytes, LastUsed: r.LastUsed, Reason: reason})
	}
	return items
}

// protectedRuntimes returns the IDs of images that are never deleted: the
// builds Xcode chose for its SDKs and, per platform, the newest
// general-purpose (not device-specific) runtime version. The chosen build is
// not always installed, so the newest version is protected as well; of
// several images of that version, the chosen one is kept if there is one.
func protectedRuntimes(inv xcode.SimInventory) map[string]bool {
	protected := map[string]bool{}
	newest := map[string]string{} // platform → version
	for _, r := range inv.Runtimes {
		if slices.Contains(inv.ChosenBuilds, r.Build) {
			protected[r.ID] = true
		}
		if r.Variant != "" {
			continue
		}
		if v, ok := newest[r.Platform]; !ok || xcode.CompareVersions(r.Version, v) > 0 {
			newest[r.Platform] = r.Version
		}
	}
	for platform, version := range newest {
		var same []xcode.RuntimeImage
		for _, r := range inv.Runtimes {
			if r.Platform == platform && r.Variant == "" && xcode.CompareVersions(r.Version, version) == 0 {
				same = append(same, r)
			}
		}
		if slices.ContainsFunc(same, func(r xcode.RuntimeImage) bool { return protected[r.ID] }) {
			continue
		}
		for _, r := range same {
			protected[r.ID] = true
		}
	}
	return protected
}

// replacement returns the build of a protected image with the same runtime
// identifier as r (another build of the same runtime), or "".
func replacement(all []xcode.RuntimeImage, r xcode.RuntimeImage, protected map[string]bool) string {
	for _, o := range all {
		if o.ID != r.ID && o.RuntimeID == r.RuntimeID && protected[o.ID] {
			return o.Build
		}
	}
	return ""
}

// sharesRuntime reports whether another image of r's runtime identifier stays
// installed.
func sharesRuntime(all []xcode.RuntimeImage, r xcode.RuntimeImage, deleted map[string]bool) bool {
	for _, o := range all {
		if o.ID != r.ID && o.RuntimeID == r.RuntimeID && !deleted[o.ID] {
			return true
		}
	}
	return false
}

// sortedRuntimes orders images by platform, then oldest version first.
func sortedRuntimes(rs []xcode.RuntimeImage) []xcode.RuntimeImage {
	rs = slices.Clone(rs)
	slices.SortStableFunc(rs, func(a, b xcode.RuntimeImage) int {
		return cmp.Or(
			cmp.Compare(a.Platform, b.Platform),
			xcode.CompareVersions(a.Version, b.Version),
			cmp.Compare(a.Variant, b.Variant),
			cmp.Compare(a.Build, b.Build),
		)
	})
	return rs
}

func notUsedFor(now, last time.Time) string {
	days := int(now.Sub(last).Hours() / 24)
	return fmt.Sprintf("not used for %d %s", days, plural(days, "day", "days"))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Total returns the combined size of items.
func Total(items []Item) int64 {
	var n int64
	for _, it := range items {
		n += it.SizeBytes
	}
	return n
}
