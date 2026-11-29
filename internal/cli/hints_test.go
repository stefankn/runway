package cli

import (
	"io"
	"slices"
	"strings"
	"testing"
)

func TestHintScanner(t *testing.T) {
	for _, tc := range []struct {
		output string
		want   []int // indexes into buildHints
	}{
		{"error: Signing for \"App\" requires a development team.\n", []int{0}},
		{"error: No Account for Team \"ABC\".\n", []int{0}},
		{"Unable to launch: the device is locked.\n", []int{1}},
		{"error: Developer Mode disabled\n", []int{2}},
		{"The application could not be launched: its profile has not been explicitly trusted by the user.\n", []int{3}},
		{"error: The device is not paired with this Mac\n", []int{4}},
		{"xcodebuild: error: Unable to find a device matching the provided destination specifier:\n", []int{5}},
		// Xcode 27.2, building an iOS-only scheme with --mac.
		{"xcodebuild: error: Unable to find a destination matching the provided destination specifier:\n" +
			"\t\t{ platform:macOS, arch:arm64e, id:00006000-0000000000000000, name:My Mac, error:My Mac’s macOS platform doesn’t match " +
			"ActorTest.app’s supported platforms. You can change ActorTest.app’s Base SDK or Supported Platforms to support My Mac. }\n", []int{5, 6}},
		{"** BUILD SUCCEEDED **\n", nil},
		{"requires a development team\nUnable to find a device matching\n", []int{0, 5}},
		{"no trailing newline: device is locked", []int{1}},
	} {
		h := newHintScanner()
		_, _ = io.WriteString(h, tc.output)
		var want []string
		for _, i := range tc.want {
			want = append(want, buildHints[i].text)
		}
		if got := h.Hints(); !slices.Equal(got, want) {
			t.Errorf("%q:\n got %q\nwant %q", tc.output, got, want)
		}
	}
}

func TestHintScannerSplitWrites(t *testing.T) {
	h := newHintScanner()
	_, _ = io.WriteString(h, "error: Signing requires a deve")
	_, _ = io.WriteString(h, "lopment team.\nnext line\n")
	if got := h.Hints(); len(got) != 1 || !strings.Contains(got[0], "--team") {
		t.Errorf("hints = %q", got)
	}
}

func TestHintScannerBoundsLongLines(t *testing.T) {
	h := newHintScanner()
	_, _ = io.WriteString(h, strings.Repeat("x", 3*maxLine))
	if len(h.partial) > maxLine {
		t.Errorf("kept %d bytes of an unfinished line", len(h.partial))
	}
}
