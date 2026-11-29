package cli

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/stefankn/runway/internal/xcode"
)

func devicesFake(stdout []byte) *xcode.FakeRunner {
	f := &xcode.FakeRunner{}
	f.Respond(xcode.FakeResult{Stdout: stdout}, "xcrun", "devicectl", "list", "devices", "--json-output", "-")
	respondThisMac(f)
	return f
}

// respondThisMac scripts system_profiler, which describes this Mac.
func respondThisMac(f *xcode.FakeRunner) {
	b, err := os.ReadFile("../xcode/testdata/system_profiler/hardware-software.json")
	if err != nil {
		panic(err)
	}
	f.Respond(xcode.FakeResult{Stdout: b}, "system_profiler", "-json", "SPHardwareDataType", "SPSoftwareDataType")
}

// testMacUDID is the provisioning UDID in the system_profiler fixture.
const testMacUDID = "00006000-0000000000000000"

func TestDevicesTable(t *testing.T) {
	out, _, err := runWith(t, devicesFake(fixture(t, "devicectl/list-devices.json")), "devices")
	if err != nil {
		t.Fatal(err)
	}
	want := "NAME                  MODEL                      OS      CONNECTION  UDID\n" +
		"My Mac                MacBook Pro                27.2.1  local       00006000-0000000000000000\n" +
		"iPad van Tester       iPad Air (5th generation)  27.2    wired       00008103-0000000000000008\n" +
		"Living Room           Apple TV 4K                26.6.1  network     0000000000000000000000000000000000000005\n" +
		"iPhone 13 van Tester  iPhone 13 mini             27.2    network     00008110-000000000000000A\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestDevicesAll(t *testing.T) {
	out, _, err := runWith(t, devicesFake(fixture(t, "devicectl/list-devices.json")), "devices", "--all")
	if err != nil {
		t.Fatal(err)
	}
	l := lines(out)
	if len(l) != 6 {
		t.Fatalf("got %d lines:\n%s", len(l), out)
	}
	if !strings.HasPrefix(l[5], "Apple Watch van Tester") || !strings.Contains(l[5], "Watch7,16 ") || !strings.Contains(l[5], " -       unavailable  ") {
		t.Errorf("unavailable row = %q", l[5])
	}
}

func TestDevicesJSON(t *testing.T) {
	out, _, err := runWith(t, devicesFake(fixture(t, "devicectl/list-devices.json")), "devices", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var devs []xcode.Device
	if err := json.Unmarshal([]byte(out), &devs); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	wantMac := xcode.Device{UDID: testMacUDID, Name: "My Mac", Model: "MacBook Pro", OSVersion: "27.2.1", Platform: "macOS",
		Connection: "local", Paired: true, DeveloperMode: true}
	if len(devs) != 4 || devs[0] != wantMac || devs[1].Connection != "wired" || !devs[1].DeveloperMode {
		t.Errorf("devices = %+v", devs)
	}
}

func TestDevicesEmpty(t *testing.T) {
	empty := []byte(`{"info": {"outcome": "success"}, "result": {"devices": []}}`)
	out, errOut, err := runWith(t, devicesFake(empty), "devices")
	if err != nil {
		t.Fatal(err)
	}
	// This Mac is still listed.
	if l := lines(out); len(l) != 2 || !strings.HasPrefix(l[1], "My Mac ") || !strings.Contains(errOut, "No devices found") {
		t.Errorf("stdout = %q, stderr = %q", out, errOut)
	}

	onlyUnavailable := []byte(`{"info": {"outcome": "success"}, "result": {"devices": [
		{"properties": {"hardware": {"udid": "W1"}, "connection": {"pairingState": "paired", "state": "unavailable"}, "state": {"name": "Watch"}}}
	]}}`)
	_, errOut, err = runWith(t, devicesFake(onlyUnavailable), "devices")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut, "Use --all") {
		t.Errorf("stderr = %q", errOut)
	}
}

// A system_profiler failure is a warning; the devices are still listed.
func TestDevicesWithoutMac(t *testing.T) {
	f := &xcode.FakeRunner{}
	f.Respond(xcode.FakeResult{Stdout: fixture(t, "devicectl/list-devices.json")}, "xcrun", "devicectl", "list", "devices", "--json-output", "-")
	f.Respond(xcode.FakeResult{Err: errors.New("boom")}, "system_profiler", "-json", "SPHardwareDataType", "SPSoftwareDataType")
	out, errOut, err := runWith(t, f, "devices")
	if err != nil {
		t.Fatal(err)
	}
	if l := lines(out); len(l) != 4 || strings.Contains(out, "My Mac") || !strings.Contains(errOut, "warning: reading this Mac's details: boom") {
		t.Errorf("stdout = %q, stderr = %q", out, errOut)
	}
}
