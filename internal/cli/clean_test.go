package cli

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stefankn/runway/internal/ui"
	"github.com/stefankn/runway/internal/xcode"
)

const (
	cleanIPad    = "00000000-0000-4000-8000-000000000102"
	cleanIOS270  = "3A1F2B9D-A494-4C5A-952C-5E6861F0A183"
	cleanIOSDuo  = "F2395C87-0A22-4D60-8E13-106E0DD7190B"
	cleanTVOS270 = "D04A6F0C-F9E5-44EF-839D-0B65B3FE860C"
)

var cleanListCommands = []string{
	"xcrun simctl list devices -j",
	"xcrun simctl list runtimes -j",
	"xcrun simctl runtime list -j",
	"xcrun simctl runtime match list -j",
}

// cleanFake answers the inventory queries with fixtures captured together
// on one Mac, and fixes the clock to the day they were captured.
func cleanFake(t *testing.T) *xcode.FakeRunner {
	t.Helper()
	orig := now
	now = func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { now = orig })

	f := &xcode.FakeRunner{}
	f.Respond(xcode.FakeResult{Stdout: fixture(t, "simctl/devices-all.json")}, "xcrun", "simctl", "list", "devices", "-j")
	f.Respond(xcode.FakeResult{Stdout: fixture(t, "simctl/runtimes-inventory.json")}, "xcrun", "simctl", "list", "runtimes", "-j")
	f.Respond(xcode.FakeResult{Stdout: fixture(t, "simctl/runtime-list.json")}, "xcrun", "simctl", "runtime", "list", "-j")
	f.Respond(xcode.FakeResult{Stdout: fixture(t, "simctl/runtime-match.json")}, "xcrun", "simctl", "runtime", "match", "list", "-j")
	return f
}

func commandStrings(f *xcode.FakeRunner) []string {
	var got []string
	for _, c := range f.Calls() {
		got = append(got, c.String())
	}
	return got
}

func TestCleanDryRun(t *testing.T) {
	f := cleanFake(t)
	stdout, stderr, err := runWith(t, f, "clean", "--dry-run", "--older-than", "10d")
	if err != nil {
		t.Fatal(err)
	}
	want := `KIND       NAME                              SIZE    LAST USED   REASON
runtime    iOS 27.0 (24A434)                 8.1 GB  2026-09-23  replaced by iOS 27.2
runtime    iOS 27.2 (24B91016s, iPhone19-4)  8.3 GB  never       device-specific, never used
runtime    tvOS 27.0 (24J360)                3.7 GB  2026-10-26  replaced by tvOS 27.2
simulator  iPad mini (A20 Pro)               2.6 GB  2026-11-07  not used for 21 days

Total: 23 GB in 3 runtimes and 1 simulator
`
	if stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", stdout, want)
	}
	if stderr != "" {
		t.Errorf("stderr = %q", stderr)
	}
	if got := commandStrings(f); !reflect.DeepEqual(got, cleanListCommands) {
		t.Errorf("commands = %q, want only the list commands", got)
	}
}

func TestCleanNothingToDo(t *testing.T) {
	f := cleanFake(t)
	stdout, _, err := runWith(t, f, "clean", "--no-runtimes", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	if stdout != "Nothing to clean up.\n" {
		t.Errorf("stdout = %q", stdout)
	}
	if got := commandStrings(f); !reflect.DeepEqual(got, cleanListCommands) {
		t.Errorf("commands = %q", got)
	}
}

func TestCleanWithoutTerminalOnlyLists(t *testing.T) {
	f := cleanFake(t)
	stdout, stderr, err := runWith(t, f, "clean")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "Total: 20 GB in 3 runtimes\n") {
		t.Errorf("stdout = %q", stdout)
	}
	if stderr != "Run `runway clean --yes` to delete them.\n" {
		t.Errorf("stderr = %q", stderr)
	}
	if got := commandStrings(f); !reflect.DeepEqual(got, cleanListCommands) {
		t.Errorf("commands = %q", got)
	}
}

func TestCleanConfirmDeclined(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer bool
		err    error
	}{
		{"no", false, nil},
		{"esc", false, ui.ErrCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := cleanFake(t)
			var asked string
			opts := &options{testRunner: f, testConfirm: func(title string) (bool, error) {
				asked = title
				return tc.answer, tc.err
			}}
			_, stderr, err := runOpts(t, opts, "clean")
			if err != nil {
				t.Fatal(err)
			}
			if asked != "Delete 3 runtimes, freeing 20 GB?" {
				t.Errorf("asked %q", asked)
			}
			if stderr != "Nothing deleted.\n" {
				t.Errorf("stderr = %q", stderr)
			}
			if got := commandStrings(f); !reflect.DeepEqual(got, cleanListCommands) {
				t.Errorf("commands = %q", got)
			}
		})
	}
}

func TestCleanConfirmedDeletes(t *testing.T) {
	f := cleanFake(t)
	opts := &options{testRunner: f, testConfirm: func(string) (bool, error) { return true, nil }}
	stdout, stderr, err := runOpts(t, opts, "clean", "--older-than", "10d")
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]string{}, cleanListCommands...),
		"xcrun simctl delete "+cleanIPad,
		"xcrun simctl runtime delete "+cleanIOS270,
		"xcrun simctl runtime delete "+cleanIOSDuo,
		"xcrun simctl runtime delete "+cleanTVOS270,
	)
	if got := commandStrings(f); !reflect.DeepEqual(got, want) {
		t.Errorf("commands:\n got %q\nwant %q", got, want)
	}
	wantTail := `Deleted 1 simulator (2.6 GB)
Deleted runtime iOS 27.0 (24A434) (8.1 GB)
Deleted runtime iOS 27.2 (24B91016s, iPhone19-4) (8.3 GB)
Deleted runtime tvOS 27.0 (24J360) (3.7 GB)
Freed 23 GB.
`
	if !strings.HasSuffix(stdout, wantTail) {
		t.Errorf("stdout:\n%s\nwant it to end with:\n%s", stdout, wantTail)
	}
	if stderr != "" {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestCleanContinuesAfterAFailure(t *testing.T) {
	f := cleanFake(t)
	fail := &xcode.ExitError{Cmd: xcode.Cmd{Name: "xcrun"}, Code: 3}
	f.Respond(xcode.FakeResult{Err: fail}, "xcrun", "simctl", "runtime", "delete", cleanIOS270)
	stdout, stderr, err := runWith(t, f, "clean", "--yes")
	if !errors.Is(err, fail) || !strings.HasPrefix(err.Error(), "1 of the deletions failed: deleting runtime: ") {
		t.Fatalf("err = %v", err)
	}
	if ec, ok := errors.AsType[ExitCoder](err); !ok || ec.ExitCode() != 3 {
		t.Errorf("exit code not propagated: %v", err)
	}
	if !strings.Contains(stderr, "runway: couldn't delete runtime iOS 27.0 (24A434): deleting runtime: ") {
		t.Errorf("stderr = %q", stderr)
	}
	calls := commandStrings(f)
	if last := calls[len(calls)-1]; last != "xcrun simctl runtime delete "+cleanTVOS270 {
		t.Errorf("last command = %q; the remaining runtimes should still be deleted", last)
	}
	if !strings.HasSuffix(stdout, "Freed 12 GB.\n") {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestCleanJSON(t *testing.T) {
	f := cleanFake(t)
	stdout, stderr, err := runWith(t, f, "clean", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Items []struct {
			Kind, ID, Name, Reason string
			SizeBytes              int64
			LastUsed               *time.Time
		}
		TotalBytes int64
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("invalid JSON %q: %v", stdout, err)
	}
	if len(got.Items) != 3 || got.Items[0].ID != cleanIOS270 || got.Items[0].Kind != "runtime" || got.TotalBytes != 8067000161+8338867041+3697822545 {
		t.Errorf("JSON = %+v", got)
	}
	if got.Items[1].LastUsed != nil {
		t.Errorf("never-used runtime has lastUsed %v", got.Items[1].LastUsed)
	}
	if stderr != "" {
		t.Errorf("stderr = %q", stderr)
	}
	if calls := commandStrings(f); !reflect.DeepEqual(calls, cleanListCommands) {
		t.Errorf("--json without --yes deleted something: %q", calls)
	}

	// With --yes, progress goes to stderr so stdout stays JSON.
	f = cleanFake(t)
	stdout, stderr, err = runWith(t, f, "clean", "--json", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(stdout)) || !strings.HasSuffix(stderr, "Freed 20 GB.\n") {
		t.Errorf("stdout = %q, stderr = %q", stdout, stderr)
	}
}

func TestCleanFlagErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--older-than", "soon"}, `invalid --older-than "soon"`},
		{[]string{"--older-than", "xd"}, `invalid --older-than "xd"`},
		{[]string{"--older-than", "0d"}, "must be more than 0"},
		{[]string{"--dry-run", "--yes"}, "none of the others can be"},
	} {
		f := cleanFake(t)
		_, _, err := runWith(t, f, append([]string{"clean"}, tc.args...)...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: err = %v, want %q", tc.args, err, tc.want)
		}
		if len(f.Calls()) != 0 {
			t.Errorf("%q: ran %q", tc.args, commandStrings(f))
		}
	}
}

func TestParseAge(t *testing.T) {
	for s, want := range map[string]time.Duration{"90d": 90 * 24 * time.Hour, "1d": 24 * time.Hour, "12h": 12 * time.Hour} {
		if got, err := parseAge(s); err != nil || got != want {
			t.Errorf("parseAge(%q) = %v, %v; want %v", s, got, err, want)
		}
	}
}
