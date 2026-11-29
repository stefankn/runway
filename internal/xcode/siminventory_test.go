package xcode

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// inventoryFake answers the four inventory queries with the Xcode 27.2
// fixtures captured together on one Mac.
func inventoryFake(t *testing.T) *FakeRunner {
	t.Helper()
	f := &FakeRunner{}
	f.Respond(FakeResult{Stdout: readFixture(t, "simctl/devices-all.json")}, "xcrun", "simctl", "list", "devices", "-j")
	f.Respond(FakeResult{Stdout: readFixture(t, "simctl/runtimes-inventory.json")}, "xcrun", "simctl", "list", "runtimes", "-j")
	f.Respond(FakeResult{Stdout: readFixture(t, "simctl/runtime-list.json")}, "xcrun", "simctl", "runtime", "list", "-j")
	f.Respond(FakeResult{Stdout: readFixture(t, "simctl/runtime-match.json")}, "xcrun", "simctl", "runtime", "match", "list", "-j")
	return f
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return tm
}

func TestListSimulatorInventoryFixture(t *testing.T) {
	f := inventoryFake(t)
	inv, err := New(f).ListSimulatorInventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	var cmds []string
	for _, c := range f.Calls() {
		cmds = append(cmds, c.String())
	}
	wantCmds := []string{
		"xcrun simctl list devices -j",
		"xcrun simctl list runtimes -j",
		"xcrun simctl runtime list -j",
		"xcrun simctl runtime match list -j",
	}
	if !reflect.DeepEqual(cmds, wantCmds) {
		t.Errorf("commands = %q, want %q", cmds, wantCmds)
	}

	wantSims := []SimDevice{
		{UDID: "00000000-0000-4000-8000-000000000101", Name: "iPhone 17", State: "Shutdown", RuntimeID: "com.apple.CoreSimulator.SimRuntime.iOS-27-2", Available: true, LastUsed: mustTime(t, "2026-11-29T09:06:30Z"), SizeBytes: 3006451712 + 589824},
		{UDID: "00000000-0000-4000-8000-000000000102", Name: "iPad mini (A20 Pro)", State: "Shutdown", RuntimeID: "com.apple.CoreSimulator.SimRuntime.iOS-27-2", Available: true, LastUsed: mustTime(t, "2026-11-07T13:14:02Z"), SizeBytes: 2639507456 + 245760},
	}
	if !reflect.DeepEqual(inv.Simulators, wantSims) {
		t.Errorf("simulators:\n got %+v\nwant %+v", inv.Simulators, wantSims)
	}

	if len(inv.Runtimes) != 5 {
		t.Fatalf("got %d runtimes, want 5: %+v", len(inv.Runtimes), inv.Runtimes)
	}
	ios270 := RuntimeImage{
		ID: "3A1F2B9D-A494-4C5A-952C-5E6861F0A183", RuntimeID: "com.apple.CoreSimulator.SimRuntime.iOS-27-0",
		Platform: "iOS", Version: "27.0", Build: "24A434", SizeBytes: 8067000161, Deletable: true, State: "Ready",
		LastUsed: mustTime(t, "2026-09-23T07:25:57Z"),
	}
	if inv.Runtimes[0] != ios270 {
		t.Errorf("runtimes[0] = %+v, want %+v", inv.Runtimes[0], ios270)
	}
	var variant RuntimeImage
	for _, r := range inv.Runtimes {
		if r.Variant != "" {
			variant = r
		}
	}
	if variant.RuntimeID != "com.apple.CoreSimulator.SimRuntime.iOS-27-2-iPhone19-4" || variant.Variant != "iPhone19-4" ||
		variant.Platform != "iOS" || !variant.LastUsed.IsZero() {
		t.Errorf("device-specific runtime = %+v", variant)
	}
	if got := variant.Name(); got != "iOS 27.2 (24B91016s, iPhone19-4)" {
		t.Errorf("Name() = %q", got)
	}
	if got := inv.Runtimes[0].Name(); got != "iOS 27.0 (24A434)" {
		t.Errorf("Name() = %q", got)
	}

	wantBuilds := []string{"24K122", "24B8117", "24S118", "24N120"}
	if !reflect.DeepEqual(inv.ChosenBuilds, wantBuilds) {
		t.Errorf("chosen builds = %q, want %q", inv.ChosenBuilds, wantBuilds)
	}
}

func TestParseSimInventoryUnavailableAndNeverUsed(t *testing.T) {
	// The fixture has no unavailable or never-booted simulators, so this
	// uses the same fields in a minimal document.
	devices := []byte(`{"devices":{"com.apple.CoreSimulator.SimRuntime.iOS-26-4":[
		{"udid":"U1","name":"iPhone 16","state":"Shutdown","isAvailable":false,"availabilityError":"runtime profile not found"},
		{"udid":"U2","name":"iPhone 17","state":"Shutdown","isAvailable":true,"dataPathSize":1000}]}}`)
	inv, err := parseSimInventory(devices, []byte(`{"runtimes":[]}`), []byte(`{}`), []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []SimDevice{
		{UDID: "U1", Name: "iPhone 16", State: "Shutdown", RuntimeID: "com.apple.CoreSimulator.SimRuntime.iOS-26-4"},
		{UDID: "U2", Name: "iPhone 17", State: "Shutdown", RuntimeID: "com.apple.CoreSimulator.SimRuntime.iOS-26-4", Available: true, SizeBytes: 1000},
	}
	if !reflect.DeepEqual(inv.Simulators, want) {
		t.Errorf("simulators:\n got %+v\nwant %+v", inv.Simulators, want)
	}
}

func TestParseSimInventoryInvalidJSON(t *testing.T) {
	ok := []byte(`{}`)
	for i, args := range [][4][]byte{
		{[]byte("x"), ok, ok, ok},
		{ok, []byte("x"), ok, ok},
		{ok, ok, []byte("x"), ok},
		{ok, ok, ok, []byte("x")},
	} {
		if _, err := parseSimInventory(args[0], args[1], args[2], args[3]); err == nil {
			t.Errorf("case %d: no error", i)
		}
	}
}

func TestListSimulatorInventoryError(t *testing.T) {
	f := inventoryFake(t)
	f.Respond(FakeResult{Err: &ExitError{Cmd: xcrun("simctl"), Code: 2}}, "xcrun", "simctl", "runtime", "list", "-j")
	_, err := New(f).ListSimulatorInventory(context.Background())
	if err == nil || !strings.HasPrefix(err.Error(), "listing simulator runtime images: ") {
		t.Fatalf("err = %v", err)
	}
}

func TestSplitRuntimeID(t *testing.T) {
	for id, want := range map[string]runtimeIDParts{
		"com.apple.CoreSimulator.SimRuntime.iOS-27-2":            {"iOS", "27.2", ""},
		"com.apple.CoreSimulator.SimRuntime.iOS-27-2-iPhone19-4": {"iOS", "27.2", "iPhone19-4"},
		"com.apple.CoreSimulator.SimRuntime.xrOS-27-2":           {"visionOS", "27.2", ""},
		"something-else": {},
	} {
		if got := splitRuntimeID(id); got != want {
			t.Errorf("splitRuntimeID(%q) = %+v, want %+v", id, got, want)
		}
	}
}

func TestSimDeleteCommands(t *testing.T) {
	ctx := context.Background()
	f := &FakeRunner{}
	c := New(f)
	var out, errOut bytes.Buffer
	if err := c.SimDelete(ctx, []string{"U1", "U2"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if err := c.SimRuntimeDelete(ctx, "IMG-1", &out, &errOut); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, cmd := range f.Calls() {
		got = append(got, cmd.String())
		if cmd.Stdout != &out || cmd.Stderr != &errOut {
			t.Errorf("%s: output is not streamed to the given writers", cmd)
		}
	}
	want := []string{"xcrun simctl delete U1 U2", "xcrun simctl runtime delete IMG-1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("commands = %q, want %q", got, want)
	}

	fail := &ExitError{Cmd: xcrun("simctl"), Code: 1}
	c = New(&FakeRunner{Default: FakeResult{Err: fail}})
	if err := c.SimDelete(ctx, []string{"U1"}, nil, nil); !errors.Is(err, fail) || !strings.HasPrefix(err.Error(), "deleting simulators: ") {
		t.Errorf("SimDelete err = %v", err)
	}
	if err := c.SimRuntimeDelete(ctx, "IMG-1", nil, nil); !errors.Is(err, fail) || !strings.HasPrefix(err.Error(), "deleting runtime: ") {
		t.Errorf("SimRuntimeDelete err = %v", err)
	}
}
