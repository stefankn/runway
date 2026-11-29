package cleanup

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/stefankn/runway/internal/xcode"
)

var now = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func daysAgo(n int) time.Time { return now.Add(-time.Duration(n) * 24 * time.Hour) }

const rtPrefix = "com.apple.CoreSimulator.SimRuntime."

func runtime(id, platform, version, build string, lastUsed time.Time) xcode.RuntimeImage {
	return xcode.RuntimeImage{
		ID: id, RuntimeID: rtPrefix + platform + "-" + dashed(version), Platform: platform, Version: version,
		Build: build, SizeBytes: 1000, Deletable: true, State: "Ready", LastUsed: lastUsed,
	}
}

func dashed(v string) string {
	b := []byte(v)
	for i, c := range b {
		if c == '.' {
			b[i] = '-'
		}
	}
	return string(b)
}

func sim(udid, name, runtimeID string, lastUsed time.Time) xcode.SimDevice {
	return xcode.SimDevice{UDID: udid, Name: name, State: "Shutdown", RuntimeID: runtimeID, Available: true, LastUsed: lastUsed, SizeBytes: 10}
}

// thisMac mirrors the fixtures in internal/xcode/testdata/simctl.
func thisMac() xcode.SimInventory {
	variant := runtime("IMG-DUO", "iOS", "27.2", "24B91016s", time.Time{})
	variant.RuntimeID += "-iPhone19-4"
	variant.Variant = "iPhone19-4"
	return xcode.SimInventory{
		Simulators: []xcode.SimDevice{
			sim("S-PHONE", "iPhone 17", rtPrefix+"iOS-27-2", daysAgo(0)),
			sim("S-IPAD", "iPad mini (A20 Pro)", rtPrefix+"iOS-27-2", daysAgo(22)),
		},
		Runtimes: []xcode.RuntimeImage{
			runtime("IMG-IOS270", "iOS", "27.0", "24A434", daysAgo(67)),
			runtime("IMG-TV270", "tvOS", "27.0", "24J360", daysAgo(34)),
			runtime("IMG-IOS272", "iOS", "27.2", "24B8117", daysAgo(21)),
			runtime("IMG-TV272", "tvOS", "27.2", "24K150", time.Time{}),
			variant,
		},
		// tvOS chose 24K122, which isn't installed.
		ChosenBuilds: []string{"24K122", "24B8117", "24S118", "24N120"},
	}
}

func summary(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, fmt.Sprintf("%s %s: %s", it.Kind, it.ID, it.Reason))
	}
	return out
}

func TestPlan(t *testing.T) {
	opts := Options{Now: now, OlderThan: DefaultOlderThan, Runtimes: true}
	for _, tc := range []struct {
		name string
		inv  func() xcode.SimInventory
		opts func(*Options)
		want []string
	}{
		{
			name: "this Mac",
			inv:  thisMac,
			want: []string{
				"runtime IMG-IOS270: replaced by iOS 27.2",
				"runtime IMG-DUO: device-specific, never used",
				"runtime IMG-TV270: replaced by tvOS 27.2",
			},
		},
		{
			name: "shorter age adds the iPad",
			inv:  thisMac,
			opts: func(o *Options) { o.OlderThan = 10 * 24 * time.Hour },
			want: []string{
				"runtime IMG-IOS270: replaced by iOS 27.2",
				"runtime IMG-DUO: device-specific, never used",
				"runtime IMG-TV270: replaced by tvOS 27.2",
				"simulator S-IPAD: not used for 22 days",
			},
		},
		{
			name: "no runtimes",
			inv:  thisMac,
			opts: func(o *Options) { o.Runtimes = false; o.OlderThan = 10 * 24 * time.Hour },
			want: []string{"simulator S-IPAD: not used for 22 days"},
		},
		{
			name: "unavailable and stale simulators, booted ones stay",
			inv: func() xcode.SimInventory {
				inv := thisMac()
				gone := sim("S-GONE", "iPhone 15", rtPrefix+"iOS-18-2", time.Time{})
				gone.Available = false
				old := sim("S-OLD", "iPhone 16", rtPrefix+"iOS-27-2", daysAgo(120))
				booted := sim("S-BOOTED", "iPhone 16e", rtPrefix+"iOS-27-2", daysAgo(200))
				booted.State = "Booted"
				inv.Simulators = append(inv.Simulators, gone, old, booted)
				inv.Runtimes = nil
				return inv
			},
			want: []string{
				"simulator S-GONE: unavailable: its runtime is missing",
				"simulator S-OLD: not used for 120 days",
			},
		},
		{
			name: "never-used simulators go only with their runtime",
			inv: func() xcode.SimInventory {
				inv := thisMac()
				inv.Simulators = append(inv.Simulators,
					sim("S-NEW", "iPhone Air", rtPrefix+"iOS-27-2", time.Time{}),
					sim("S-DEFAULT", "iPhone 17 Pro", rtPrefix+"iOS-27-0", time.Time{}),
				)
				return inv
			},
			want: []string{
				"runtime IMG-IOS270: replaced by iOS 27.2, 1 unused simulator",
				"runtime IMG-DUO: device-specific, never used",
				"runtime IMG-TV270: replaced by tvOS 27.2",
				"simulator S-DEFAULT: its runtime iOS 27.0 is deleted",
			},
		},
		{
			name: "a recently used simulator keeps an old runtime",
			inv: func() xcode.SimInventory {
				inv := thisMac()
				inv.Simulators = append(inv.Simulators, sim("S-27", "iPhone 16", rtPrefix+"iOS-27-0", daysAgo(5)))
				return inv
			},
			want: []string{
				"runtime IMG-DUO: device-specific, never used",
				"runtime IMG-TV270: replaced by tvOS 27.2",
			},
		},
		{
			name: "a booted simulator keeps its runtime even when stale",
			inv: func() xcode.SimInventory {
				inv := thisMac()
				s := sim("S-27", "iPhone 16", rtPrefix+"iOS-27-0", daysAgo(300))
				s.State = "Booted"
				inv.Simulators = append(inv.Simulators, s)
				return inv
			},
			want: []string{
				"runtime IMG-DUO: device-specific, never used",
				"runtime IMG-TV270: replaced by tvOS 27.2",
			},
		},
		{
			name: "a stale simulator doesn't keep its runtime",
			inv: func() xcode.SimInventory {
				inv := thisMac()
				inv.Simulators = append(inv.Simulators, sim("S-27", "iPhone 16", rtPrefix+"iOS-27-0", daysAgo(100)))
				return inv
			},
			want: []string{
				"runtime IMG-IOS270: replaced by iOS 27.2, 1 unused simulator",
				"runtime IMG-DUO: device-specific, never used",
				"runtime IMG-TV270: replaced by tvOS 27.2",
				"simulator S-27: not used for 100 days",
			},
		},
		{
			name: "another build of the chosen runtime",
			inv: func() xcode.SimInventory {
				inv := thisMac()
				inv.Runtimes = append(inv.Runtimes, runtime("IMG-IOS272-OLD", "iOS", "27.2", "24B5070a", daysAgo(1)))
				return inv
			},
			want: []string{
				"runtime IMG-IOS270: replaced by iOS 27.2",
				"runtime IMG-IOS272-OLD: replaced by build 24B8117",
				"runtime IMG-DUO: device-specific, never used",
				"runtime IMG-TV270: replaced by tvOS 27.2",
			},
		},
		{
			name: "recently used device-specific runtime stays",
			inv: func() xcode.SimInventory {
				inv := thisMac()
				inv.Runtimes[4].LastUsed = daysAgo(3)
				return inv
			},
			want: []string{
				"runtime IMG-IOS270: replaced by iOS 27.2",
				"runtime IMG-TV270: replaced by tvOS 27.2",
			},
		},
		{
			name: "not deletable, and unusable",
			inv: func() xcode.SimInventory {
				inv := thisMac()
				inv.Runtimes[0].Deletable = false
				inv.Runtimes[4].State = "Unusable"
				inv.Runtimes[1].State = "Staged"
				inv.Runtimes[4].LastUsed = daysAgo(3)
				return inv
			},
			want: []string{
				"runtime IMG-DUO: unusable",
				"runtime IMG-TV270: unusable (state Staged)",
			},
		},
		{
			name: "the only runtime of a platform stays, even unused",
			inv: func() xcode.SimInventory {
				return xcode.SimInventory{Runtimes: []xcode.RuntimeImage{runtime("IMG-WATCH", "watchOS", "27.2", "24S999", time.Time{})}}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := opts
			if tc.opts != nil {
				tc.opts(&o)
			}
			got := summary(Plan(tc.inv(), o))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Plan:\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestPlanItemDetails(t *testing.T) {
	inv := thisMac()
	inv.Simulators[1].LastUsed = daysAgo(91)
	items := Plan(inv, Options{Now: now, OlderThan: DefaultOlderThan, Runtimes: true})
	want := Item{Kind: Simulator, ID: "S-IPAD", Name: "iPad mini (A20 Pro)", SizeBytes: 10, LastUsed: daysAgo(91), Reason: "not used for 91 days"}
	if last := items[len(items)-1]; last != want {
		t.Errorf("simulator item = %+v, want %+v", last, want)
	}
	if first := items[0]; first.Name != "iOS 27.0 (24A434)" || first.SizeBytes != 1000 || first.LastUsed != daysAgo(67) {
		t.Errorf("runtime item = %+v", first)
	}
	if got := Total(items); got != 3010 {
		t.Errorf("Total = %d, want 3010", got)
	}
}
