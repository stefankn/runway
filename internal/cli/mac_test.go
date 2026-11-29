package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stefankn/runway/internal/xcode"
)

// macApp is a scripted Mac app for macFake: its launch result, and whether
// a copy is already running before runway starts it.
type macApp struct {
	launch  xcode.FakeResult
	running bool // a copy is running before `run`
	// registerErr is the result of lsregister after a build.
	registerErr error

	mu       sync.Mutex
	exe      string // the executable's path, once known
	launched bool
}

// macFake answers the commands `run`, `build` and `logs` make for --mac. A
// running copy quits on `kill -TERM`. It returns the fake and the path of
// the app's executable.
func macFake(t *testing.T, dir string, app *macApp) (*xcode.FakeRunner, string) {
	t.Helper()
	products := filepath.Join(dir, ".build", "runway", "Build", "Products", "Debug")
	app.exe = filepath.Join(products, "ActorTest.app", "Contents", "MacOS", "ActorTest")
	// A previous build, for --no-build.
	if err := os.MkdirAll(filepath.Dir(app.exe), 0o755); err != nil {
		t.Fatal(err)
	}
	settings := fmt.Sprintf(`[{"target": "ActorTest", "buildSettings": {"WRAPPER_EXTENSION": "app", "WRAPPER_NAME": "ActorTest.app",
		"EXECUTABLE_NAME": "ActorTest", "EXECUTABLE_PATH": "ActorTest.app/Contents/MacOS/ActorTest", "TARGET_BUILD_DIR": %q,
		"PRODUCT_BUNDLE_IDENTIFIER": %q, "PLATFORM_NAME": "macosx"}}]`, products, testBundleID)
	appPattern := "^" + regexp.QuoteMeta(app.exe) + "( |$)"

	f := &xcode.FakeRunner{}
	respondThisMac(f)
	f.Handler = func(c xcode.Cmd) (xcode.FakeResult, bool) {
		app.mu.Lock()
		defer app.mu.Unlock()
		line := c.Name + " " + strings.Join(c.Args, " ")
		switch {
		case c.Name == "system_profiler":
			return xcode.FakeResult{}, false // respondThisMac
		case strings.HasPrefix(line, "xcodebuild -list"):
			return xcode.FakeResult{Stdout: fixture(t, "xcodebuild/list-project.json")}, true
		case strings.HasPrefix(line, "xcodebuild -showBuildSettings"):
			return xcode.FakeResult{Stdout: []byte(settings)}, true
		case strings.HasPrefix(line, "xcodebuild build"):
			return buildOK, true
		case strings.HasSuffix(c.Name, "/lsregister") && slices.Equal(c.Args, []string{"-f", filepath.Join(products, "ActorTest.app")}):
			return xcode.FakeResult{Err: app.registerErr}, true
		case c.Name == "pgrep" && slices.Equal(c.Args, []string{"-f", appPattern}):
			if app.running {
				return xcode.FakeResult{Stdout: []byte("777\n")}, true
			}
			return xcode.FakeResult{Err: &xcode.ExitError{Cmd: c, Code: 1}}, true
		case line == "kill -TERM 777":
			app.running = false
			return xcode.FakeResult{}, true
		case c.Name == app.exe:
			app.launched = true
			return app.launch, true
		}
		t.Errorf("unexpected command: %s", c)
		return xcode.FakeResult{}, true
	}
	return f, app.exe
}

// macFlow is flow(f, 3) with pgrep's long pattern and lsregister's paths
// left out.
func macFlow(f *xcode.FakeRunner) []string {
	got := flow(f, 3)
	for i, l := range got {
		switch {
		case strings.HasPrefix(l, "pgrep -f "):
			got[i] = "pgrep -f"
		case strings.Contains(l, "/lsregister -f "):
			got[i] = "lsregister -f"
		}
	}
	return got
}

func macRunSetup(t *testing.T) string {
	t.Helper()
	clearEnv(t)
	return projectDir(t, []string{"ActorTest.xcodeproj"}, nil)
}

func TestRunMacFlow(t *testing.T) {
	dir := macRunSetup(t)
	app := &macApp{launch: xcode.FakeResult{Stdout: []byte("hello from the Mac app\n")}}
	f, exe := macFake(t, dir, app)
	out, errOut, err := runOpts(t, &options{workDir: dir, testRunner: f}, "run", "--mac", "--env", "API_URL=http://x", "--", "-flag", "two words")
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}

	want := []string{
		"system_profiler -json SPHardwareDataType",
		"xcodebuild build -project",
		"xcodebuild -showBuildSettings -json",
		"lsregister -f",
		"pgrep -f",
		exe + " -flag two words",
	}
	if got := macFlow(f); !slices.Equal(got, want) {
		t.Errorf("flow:\n got %q\nwant %q", got, want)
	}
	if got := argAfter(commandArgs(t, f, "xcodebuild build"), "-destination"); got != "platform=macOS,id="+testMacUDID {
		t.Errorf("build destination = %q", got)
	}
	var launch xcode.Cmd
	for _, c := range f.Calls() {
		if c.Name == exe {
			launch = c
		}
	}
	if !slices.Equal(launch.Args, []string{"-flag", "two words"}) || !slices.Equal(launch.Env, []string{"NSUnbufferedIO=YES", "API_URL=http://x"}) {
		t.Errorf("launch = %s", launch)
	}
	if !strings.Contains(out, "hello from the Mac app") {
		t.Errorf("app output missing from stdout: %q", out)
	}
	for _, s := range []string{"Building ActorTest (Debug) for My Mac (macOS 27.2.1)", "Launching " + testBundleID + " on My Mac (Ctrl-C to stop)"} {
		if !strings.Contains(errOut, s) {
			t.Errorf("stderr is missing %q:\n%s", s, errOut)
		}
	}
	if hasCommand(f, "kill") {
		t.Error("nothing was running; nothing should be killed")
	}
}

func TestRunMacCatalyst(t *testing.T) {
	dir := macRunSetup(t)
	f, _ := macFake(t, dir, &macApp{})
	_, errOut, err := runOpts(t, &options{workDir: dir, testRunner: f}, "run", "--mac", "catalyst")
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	if got := argAfter(commandArgs(t, f, "xcodebuild build"), "-destination"); got != "platform=macOS,variant=Mac Catalyst,id="+testMacUDID {
		t.Errorf("build destination = %q", got)
	}
	if !strings.Contains(errOut, "for My Mac (Mac Catalyst)") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestRunMacConfigured(t *testing.T) {
	clearEnv(t)
	dir := projectDir(t, []string{"ActorTest.xcodeproj"}, map[string]string{".runway.toml": `destination = "mac:catalyst"`})
	f, _ := macFake(t, dir, &macApp{})
	if _, errOut, err := runOpts(t, &options{workDir: dir, testRunner: f}, "run"); err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	if got := argAfter(commandArgs(t, f, "xcodebuild build"), "-destination"); !strings.Contains(got, "variant=Mac Catalyst") {
		t.Errorf("build destination = %q", got)
	}
}

func TestRunMacReplacesRunningCopy(t *testing.T) {
	dir := macRunSetup(t)
	app := &macApp{running: true}
	f, exe := macFake(t, dir, app)
	_, errOut, err := runOpts(t, &options{workDir: dir, testRunner: f}, "run", "--mac", "--no-build")
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	got := macFlow(f)
	i, j := slices.Index(got, "kill -TERM 777"), slices.Index(got, exe)
	if i < 0 || j < i {
		t.Errorf("the running copy wasn't stopped before the launch: %q", got)
	}
	if !strings.Contains(errOut, "Stopping the running ActorTest.app…") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestRunMacAppExitStatus(t *testing.T) {
	dir := macRunSetup(t)
	f, exe := macFake(t, dir, &macApp{launch: xcode.FakeResult{Err: &xcode.ExitError{Cmd: xcode.Cmd{Name: "ActorTest"}, Code: 3}}})
	_, _, err := runOpts(t, &options{workDir: dir, testRunner: f}, "run", "--mac", "--no-build")
	if ec, ok := errors.AsType[ExitCoder](err); !ok || ec.ExitCode() != 3 {
		t.Errorf("err = %v, want the app's exit status 3", err)
	}
	if got := macFlow(f); got[len(got)-1] != exe {
		t.Errorf("ran commands after the app exited by itself: %q", got)
	}
}

func TestRunMacCtrlC(t *testing.T) {
	dir := macRunSetup(t)
	app := &macApp{launch: xcode.FakeResult{Block: true}}
	f, exe := macFake(t, dir, app)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, err := runOptsCtx(t, ctx, &options{workDir: dir, testRunner: f}, "run", "--mac", "--no-build")
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !hasCommand(f, exe) {
		if time.Now().After(deadline) {
			t.Fatal("app was never launched")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel() // Ctrl-C: cancelling the launch context interrupts the app

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled (exit 130)", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after Ctrl-C")
	}
	// The safety net looks for a surviving copy after the app has stopped.
	if got := macFlow(f); got[len(got)-1] != "pgrep -f" {
		t.Errorf("commands after Ctrl-C = %q", got)
	}
}

func TestRunMacTimeoutAndUntil(t *testing.T) {
	dir := macRunSetup(t)
	f, _ := macFake(t, dir, &macApp{launch: xcode.FakeResult{Block: true}})
	errOut, err := runUntil(t, &options{workDir: dir, testRunner: f}, "run", "--mac", "--no-build", "--timeout", "50ms")
	if err != nil || !strings.Contains(errOut, "Stopped the app after 50ms (--timeout)") {
		t.Errorf("--timeout: err = %v, stderr = %q", err, errOut)
	}

	f, _ = macFake(t, dir, &macApp{launch: xcode.FakeResult{Block: true, Stdout: []byte("starting\nLoaded 20 items\n")}})
	errOut, err = runUntil(t, &options{workDir: dir, testRunner: f}, "run", "--mac", "--no-build", "--until", `Loaded \d+ items`, "--timeout", "1m")
	if err != nil || !strings.Contains(errOut, "Stopped the app: output matched --until") {
		t.Errorf("--until: err = %v, stderr = %q", err, errOut)
	}
}

func TestRunMacLogs(t *testing.T) {
	drain := logDrain
	logDrain = time.Millisecond
	t.Cleanup(func() { logDrain = drain })

	dir := macRunSetup(t)
	f, _ := macFake(t, dir, &macApp{launch: xcode.FakeResult{Block: true}})
	withMacLogStream(t, f, fixture(t, "log/stream.ndjson"))
	if _, err := runUntil(t, &options{workDir: dir, testRunner: f}, "run", "--mac", "--no-build", "--logs", "--until", "log │ .*Simulator is not supported"); err != nil {
		t.Errorf("err = %v, want a match in the log", err)
	}
	stream := commandArgs(t, f, "log stream")
	if p := argAfter(stream, "--predicate"); !strings.HasPrefix(p, `subsystem == "`+testBundleID+`" AND eventMessage != "runway-`) {
		t.Errorf("log stream predicate = %q", p)
	}
	if !hasCommand(f, "kill -INT "+logPID) {
		t.Errorf("the log stream was not stopped: %q", flow(f, 3))
	}
}

// withMacLogStream makes f run a host `log stream` that prints stdout and
// stops on `kill -INT`, like withLogStream does for a simulator.
func withMacLogStream(t *testing.T, f *xcode.FakeRunner, stdout []byte) {
	t.Helper()
	inner := f.Handler
	f.Handler = func(c xcode.Cmd) (xcode.FakeResult, bool) {
		line := c.Name + " " + strings.Join(c.Args, " ")
		switch {
		case strings.HasPrefix(line, "log stream "):
			return xcode.FakeResult{Block: true, Stdout: stdout}, true
		case c.Name == "pgrep" && strings.HasPrefix(c.Args[len(c.Args)-1], "^log stream"):
			return xcode.FakeResult{Stdout: []byte(logPID + "\n")}, true
		case line == "kill -INT "+logPID:
			go func() {
				for _, p := range f.Processes() {
					if p.Cmd.Name == "log" {
						p.Exit(nil)
					}
				}
			}()
			return xcode.FakeResult{}, true
		}
		return inner(c)
	}
}

func TestBuildMac(t *testing.T) {
	dir := macRunSetup(t)
	f, _ := macFake(t, dir, &macApp{})
	out, errOut, err := runOpts(t, &options{workDir: dir, testRunner: f}, "build", "--mac")
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	if got := argAfter(commandArgs(t, f, "xcodebuild build"), "-destination"); got != "platform=macOS,id="+testMacUDID {
		t.Errorf("build destination = %q", got)
	}
	if !strings.Contains(out, ".build/runway/Build/Products/Debug/ActorTest.app") {
		t.Errorf("stdout = %q", out)
	}

	_, _, err = runOpts(t, &options{workDir: dir, testRunner: f}, "build", "--mac", "--sim")
	if err == nil || !strings.Contains(err.Error(), "none of the others can be") {
		t.Errorf("--mac --sim: err = %v", err)
	}
	_, _, err = runOpts(t, &options{workDir: dir, testRunner: f}, "build", "--mac", "ipad")
	if err == nil || !strings.Contains(err.Error(), `invalid --mac value "ipad"`) {
		t.Errorf("--mac ipad: err = %v", err)
	}
}

func TestBuildMacRefreshesApp(t *testing.T) {
	dir := macRunSetup(t)
	f, exe := macFake(t, dir, &macApp{})
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(bundle, old, old); err != nil {
		t.Fatal(err)
	}
	if _, errOut, err := runOpts(t, &options{workDir: dir, testRunner: f}, "build", "--mac"); err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	args := commandArgs(t, f, "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister")
	if !slices.Equal(args, []string{"-f", bundle}) {
		t.Errorf("lsregister args = %q", args)
	}
	if fi, err := os.Stat(bundle); err != nil || !fi.ModTime().After(old) {
		t.Errorf("bundle modification date wasn't updated: %v", err)
	}
}

func TestBuildMacRefreshFailureIsNotFatal(t *testing.T) {
	dir := macRunSetup(t)
	app := &macApp{registerErr: errors.New("lsregister failed")}
	f, _ := macFake(t, dir, app)
	_, errOut, err := runOpts(t, &options{workDir: dir, testRunner: f}, "build", "--mac")
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	if strings.Contains(errOut, "warning:") {
		t.Errorf("warning shown without --verbose: %q", errOut)
	}
	f, _ = macFake(t, dir, app)
	_, errOut, err = runOpts(t, &options{workDir: dir, testRunner: f}, "-v", "build", "--mac")
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	if !strings.Contains(errOut, "warning: registering the app with LaunchServices: lsregister failed") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestLogsMac(t *testing.T) {
	dir := macRunSetup(t)
	f, _ := macFake(t, dir, &macApp{})
	withMacLogStream(t, f, fixture(t, "log/stream.ndjson"))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var out, errOut string
	go func() {
		var err error
		out, errOut, err = runOptsCtx(t, ctx, &options{workDir: dir, testRunner: f}, "logs", "--mac")
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !hasCommand(f, "log stream") {
		if time.Now().After(deadline) {
			t.Fatal("log stream never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // let the fixture's lines arrive
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("logs did not return after Ctrl-C")
	}
	if !strings.Contains(out, "Simulator is not supported") || !strings.Contains(errOut, "Streaming "+testBundleID+" on My Mac") {
		t.Errorf("stdout = %q\nstderr = %q", out, errOut)
	}
	if !hasCommand(f, "kill -INT "+logPID) {
		t.Errorf("the log stream was not stopped: %q", flow(f, 3))
	}
}

func TestLogsMacLast(t *testing.T) {
	dir := macRunSetup(t)
	f, _ := macFake(t, dir, &macApp{})
	inner := f.Handler
	f.Handler = func(c xcode.Cmd) (xcode.FakeResult, bool) {
		if c.Name == "log" {
			return xcode.FakeResult{}, true
		}
		return inner(c)
	}
	if _, errOut, err := runOpts(t, &options{workDir: dir, testRunner: f}, "logs", "--mac", "--last", "5m"); err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	want := []string{"show", "--style", "ndjson", "--info", "--debug", "--predicate", `subsystem == "` + testBundleID + `"`, "--last", "5m"}
	if got := commandArgs(t, f, "log show"); !slices.Equal(got, want) {
		t.Errorf("log show args = %q, want %q", got, want)
	}
}

func TestScreenshotRejectsMac(t *testing.T) {
	dir := macRunSetup(t)
	f, _ := macFake(t, dir, &macApp{})
	_, _, err := runOpts(t, &options{workDir: dir, testRunner: f}, "screenshot", "--mac")
	if err == nil || err.Error() != "screenshot works with simulators only (--sim)" {
		t.Errorf("err = %v", err)
	}
}
