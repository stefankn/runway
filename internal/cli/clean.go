package cli

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/stefankn/runway/internal/cleanup"
	"github.com/stefankn/runway/internal/ui"
)

type cleanFlags struct {
	olderThan          string
	noRuntimes, dryRun bool
	yes, json          bool
}

func newCleanCommand(opts *options) *cobra.Command {
	var f cleanFlags
	cmd := &cobra.Command{
		Use:   "clean",
		Short: "Delete unused simulators and simulator runtimes to free disk space",
		Long: `Delete simulators and simulator runtimes that are no longer used, to free
disk space. runway lists what it would delete and how much space that frees,
and asks before deleting anything.

It deletes:
  - simulators that are unavailable because their runtime is gone
  - simulators not used for --older-than (default 90d)
  - runtimes replaced by a newer version or build of the same platform
  - device-specific runtimes not used for --older-than, and unusable runtimes
  - never-used simulators on a runtime that is deleted

It never deletes a booted simulator, a runtime that a remaining simulator
uses, the runtime builds the selected Xcode uses for its SDKs, or the newest
runtime of each platform. --no-runtimes keeps all runtimes.

Without a terminal, runway only lists what it would delete unless --yes is
given. Deleted runtimes can be downloaded again in Xcode (Settings →
Components) or with xcodebuild -downloadPlatform.`,
		Example: `  runway clean                   # list, then ask
  runway clean --dry-run         # only list
  runway clean --older-than 30d
  runway clean --no-runtimes --yes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return opts.runClean(cmd, &f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.olderThan, "older-than", "90d", "delete simulators not used for this long, e.g. 30d or 12h")
	fl.BoolVar(&f.noRuntimes, "no-runtimes", false, "keep all simulator runtimes")
	fl.BoolVar(&f.dryRun, "dry-run", false, "only list what would be deleted")
	fl.BoolVarP(&f.yes, "yes", "y", false, "delete without asking")
	fl.BoolVar(&f.json, "json", false, "print the list as JSON (deletes only with --yes)")
	cmd.MarkFlagsMutuallyExclusive("dry-run", "yes")
	return cmd
}

// parseAge parses "<n>d" (days) or a Go duration such as "12h".
func parseAge(s string) (time.Duration, error) {
	var d time.Duration
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil {
			return 0, fmt.Errorf("invalid --older-than %q: use days such as 90d, or a duration such as 12h", s)
		}
		d = time.Duration(n) * 24 * time.Hour
	} else {
		var err error
		if d, err = time.ParseDuration(s); err != nil {
			return 0, fmt.Errorf("invalid --older-than %q: use days such as 90d, or a duration such as 12h", s)
		}
	}
	if d <= 0 {
		return 0, fmt.Errorf("invalid --older-than %q: must be more than 0", s)
	}
	return d, nil
}

func (o *options) runClean(cmd *cobra.Command, f *cleanFlags) error {
	age, err := parseAge(f.olderThan)
	if err != nil {
		return err
	}
	ctx, client := cmd.Context(), o.client(cmd)
	stdout, stderr := cmd.OutOrStdout(), cmd.ErrOrStderr()

	inv, err := client.ListSimulatorInventory(ctx)
	if err != nil {
		return err
	}
	items := cleanup.Plan(inv, cleanup.Options{Now: now(), OlderThan: age, Runtimes: !f.noRuntimes})
	total := cleanup.Total(items)

	// Progress goes to stderr with --json, so stdout stays valid JSON.
	progress := stdout
	if f.json {
		progress = stderr
		if err := writeJSON(stdout, struct {
			Items      []cleanup.Item `json:"items"`
			TotalBytes int64          `json:"totalBytes"`
		}{append([]cleanup.Item{}, items...), total}); err != nil {
			return err
		}
	} else if err := printCleanPlan(stdout, items, total); err != nil {
		return err
	}
	if len(items) == 0 || f.dryRun {
		return nil
	}

	if !f.yes {
		if f.json {
			return nil
		}
		confirm := o.confirm(cmd)
		if confirm == nil {
			fmt.Fprintln(stderr, "Run `runway clean --yes` to delete them.")
			return nil
		}
		ok, err := confirm(fmt.Sprintf("Delete %s, freeing %s?", countItems(items), ui.FormatBytes(total)))
		if err != nil && !errors.Is(err, ui.ErrCancelled) {
			return err
		}
		if !ok {
			fmt.Fprintln(stderr, "Nothing deleted.")
			return nil
		}
	}

	var (
		freed    int64
		failed   int
		firstErr error
	)
	fail := func(what string, err error) {
		fmt.Fprintf(stderr, "runway: couldn't delete %s: %v\n", what, err)
		failed++
		if firstErr == nil {
			firstErr = err
		}
	}

	// Simulators first, in one call, so no runtime delete has to shut one down.
	var sims []cleanup.Item
	for _, it := range items {
		if it.Kind == cleanup.Simulator {
			sims = append(sims, it)
		}
	}
	if len(sims) > 0 {
		udids := make([]string, len(sims))
		for i, s := range sims {
			udids[i] = s.ID
		}
		if err := client.SimDelete(ctx, udids, progress, stderr); err != nil {
			if ctx.Err() != nil {
				return err
			}
			fail(countItems(sims), err)
		} else {
			size := cleanup.Total(sims)
			freed += size
			fmt.Fprintf(progress, "Deleted %s (%s)\n", countItems(sims), ui.FormatBytes(size))
		}
	}
	for _, it := range items {
		if it.Kind != cleanup.Runtime {
			continue
		}
		if err := client.SimRuntimeDelete(ctx, it.ID, progress, stderr); err != nil {
			if ctx.Err() != nil {
				return err
			}
			fail("runtime "+it.Name, err)
			continue
		}
		freed += it.SizeBytes
		fmt.Fprintf(progress, "Deleted runtime %s (%s)\n", it.Name, ui.FormatBytes(it.SizeBytes))
	}

	fmt.Fprintf(progress, "Freed %s.\n", ui.FormatBytes(freed))
	if firstErr != nil {
		return fmt.Errorf("%d of the deletions failed: %w", failed, firstErr)
	}
	return nil
}

func printCleanPlan(w io.Writer, items []cleanup.Item, total int64) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(w, "Nothing to clean up.")
		return err
	}
	st := ui.NewStyler(w)
	t := ui.Table{Header: []string{"KIND", "NAME", "SIZE", "LAST USED", "REASON"}, HeaderStyle: st.Bold}
	for _, it := range items {
		last := "never"
		if !it.LastUsed.IsZero() {
			last = it.LastUsed.Local().Format("2006-01-02")
		}
		t.Rows = append(t.Rows, ui.Row{Cells: []string{string(it.Kind), it.Name, ui.FormatBytes(it.SizeBytes), last, it.Reason}})
	}
	if err := t.Render(w); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "\nTotal: %s in %s\n", ui.FormatBytes(total), countItems(items))
	return err
}

// countItems describes items as e.g. "3 runtimes and 1 simulator".
func countItems(items []cleanup.Item) string {
	var runtimes, sims int
	for _, it := range items {
		if it.Kind == cleanup.Runtime {
			runtimes++
		} else {
			sims++
		}
	}
	var parts []string
	if runtimes > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", runtimes, pluralize(runtimes, "runtime", "runtimes")))
	}
	if sims > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", sims, pluralize(sims, "simulator", "simulators")))
	}
	return strings.Join(parts, " and ")
}

func pluralize(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
