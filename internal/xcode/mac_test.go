package xcode

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestParseThisMac(t *testing.T) {
	m, err := parseThisMac(readFixture(t, "system_profiler/hardware-software.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := Device{
		UDID: "00006000-0000000000000000", Name: "My Mac", Model: "MacBook Pro", OSVersion: "27.2.1",
		Platform: "macOS", Connection: ConnectionLocal, Paired: true, DeveloperMode: true,
	}
	if m != want {
		t.Errorf("got %+v\nwant %+v", m, want)
	}
	if !m.Available() {
		t.Error("this Mac is not available")
	}
}

func TestParseThisMacErrors(t *testing.T) {
	for _, doc := range []string{
		"not json",
		`{"SPHardwareDataType": []}`,
		`{"SPHardwareDataType": [{"machine_name": "Mac mini"}]}`, // no provisioning UDID
	} {
		if m, err := parseThisMac([]byte(doc)); err == nil {
			t.Errorf("%s: got %+v, want an error", doc, m)
		}
	}
	// The model falls back to the model identifier, and no software section
	// leaves the version empty.
	m, err := parseThisMac([]byte(`{"SPHardwareDataType": [{"machine_model": "Mac14,3", "provisioning_UDID": "U"}]}`))
	if err != nil || m.Model != "Mac14,3" || m.OSVersion != "" {
		t.Errorf("got %+v, %v", m, err)
	}
}

func TestMacOSVersion(t *testing.T) {
	for in, want := range map[string]string{
		"macOS 27.2.1 (26B131)": "27.2.1",
		"macOS 27.2 (26B52)":    "27.2",
		"":                      "",
		"macOS":                 "",
	} {
		if got := macOSVersion(in); got != want {
			t.Errorf("macOSVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMacDestination(t *testing.T) {
	m := Device{UDID: "00006000-0000000000000000"}
	if got := MacDestination(m, false); got != "platform=macOS,id=00006000-0000000000000000" {
		t.Errorf("native: %q", got)
	}
	if got := MacDestination(m, true); got != "platform=macOS,variant=Mac Catalyst,id=00006000-0000000000000000" {
		t.Errorf("catalyst: %q", got)
	}
}

func TestMacLaunch(t *testing.T) {
	f := &FakeRunner{}
	app := AppProduct{ExecutablePath: "/b/Debug/My App.app/Contents/MacOS/My App"}
	var out bytes.Buffer
	f.Respond(FakeResult{Stdout: []byte("hello\n")}, app.ExecutablePath, "-Flag", "YES")
	p, err := New(f).MacLaunch(context.Background(), app, []string{"-Flag", "YES"}, []string{"API_URL=http://x"}, ConsoleIO{Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	c := f.Calls()[0]
	if c.Name != app.ExecutablePath || !slices.Equal(c.Args, []string{"-Flag", "YES"}) {
		t.Errorf("command = %s", c)
	}
	if want := []string{"NSUnbufferedIO=YES", "API_URL=http://x"}; !slices.Equal(c.Env, want) {
		t.Errorf("env = %q, want %q", c.Env, want)
	}
	if out.String() != "hello\n" {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestRefreshMacApp(t *testing.T) {
	app := filepath.Join(t.TempDir(), "My App.app")
	if err := os.Mkdir(app, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(app, old, old); err != nil {
		t.Fatal(err)
	}
	f := &FakeRunner{}
	if err := New(f).RefreshMacApp(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	want := []string{lsregister, "-f", app}
	if c := f.Calls(); len(c) != 1 || !slices.Equal(append([]string{c[0].Name}, c[0].Args...), want) {
		t.Errorf("calls = %v, want %q", c, want)
	}
	if fi, err := os.Stat(app); err != nil || !fi.ModTime().After(old) {
		t.Errorf("modification date wasn't updated: %v", err)
	}

	f = &FakeRunner{}
	if err := New(f).RefreshMacApp(context.Background(), filepath.Join(t.TempDir(), "Missing.app")); err == nil || len(f.Calls()) != 0 {
		t.Errorf("missing bundle: err = %v, calls = %v", err, f.Calls())
	}
}

func TestMacAppPIDs(t *testing.T) {
	f := &FakeRunner{}
	// The path is a regular expression: its dots and parentheses are quoted.
	f.Respond(FakeResult{Stdout: []byte("12\n34\n")}, "pgrep", "-f", `^/b/Debug \(1\)/A\.app/Contents/MacOS/A( |$)`)
	c := New(f)
	if got := c.MacAppPIDs(context.Background(), "/b/Debug (1)/A.app/Contents/MacOS/A"); !slices.Equal(got, []int{12, 34}) {
		t.Errorf("pids = %v (commands %q)", got, callStrings(f))
	}
	f.Default = FakeResult{Err: &ExitError{Code: 1}} // pgrep: no match
	if got := c.MacAppPIDs(context.Background(), "/other"); got != nil {
		t.Errorf("no match: pids = %v", got)
	}
	if err := c.MacTerminate(context.Background(), 12); err == nil {
		t.Error("MacTerminate ignored kill's failure")
	}
	f.Default = FakeResult{}
	_ = c.MacTerminate(context.Background(), 12)
	if got := callStrings(f); got[len(got)-1] != "kill -TERM 12" {
		t.Errorf("terminate = %q", got[len(got)-1])
	}
}

func TestMacLogStreamArgsAndStop(t *testing.T) {
	fastLogStop(t)
	f := &FakeRunner{}
	f.Respond(FakeResult{Block: true, Stdout: []byte("{\"eventType\":\"logEvent\"}\n")},
		"log", "stream", "--style", "ndjson", "--level", "debug",
		"--predicate", `subsystem == "com.example.app" AND eventMessage != "runway-test"`)
	f.Respond(FakeResult{Stdout: []byte("99\n")}, "pgrep", "-f", "^log stream .*runway-test")

	var out bytes.Buffer
	s, err := New(f).MacLogStream(context.Background(), LogFilter{Subsystem: "com.example.app"}, LogOutput{Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	s.Stop(context.Background())
	<-s.Done()
	if got := callStrings(f); !slices.Equal(got[1:], []string{"pgrep -f '^log stream .*runway-test'", "kill -INT 99"}) {
		t.Errorf("stop commands = %q", got[1:])
	}
	if out.String() != "{\"eventType\":\"logEvent\"}\n" {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestMacLogShow(t *testing.T) {
	f := &FakeRunner{}
	if err := New(f).MacLogShow(context.Background(), "5m", LogFilter{Level: LevelInfo, Subsystem: "s"}, LogOutput{}); err != nil {
		t.Fatal(err)
	}
	if got, want := callStrings(f), []string{`log show --style ndjson --info --predicate 'subsystem == "s"' --last 5m`}; !slices.Equal(got, want) {
		t.Errorf("commands = %q, want %q", got, want)
	}
}
