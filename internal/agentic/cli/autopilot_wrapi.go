package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Szmelc-INC/Agentic-101/internal/autopilot"
)

// apWrapi is `agentic autopilot wrapi …`: the WrAPI lane.
func apWrapi(e *Env) *cobra.Command {
	status := withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, _ []string) error {
		v, err := ap.LaneStatus(cmd.Context())
		if v == nil {
			return err
		}
		if e.JSON {
			return e.PrintJSON(v)
		}
		out := autopilot.RenderLane(e.St, *v, 15)
		if len(v.Ratings) > 0 {
			out += "\n" + autopilot.RenderRatings(v.Ratings[:min(5, len(v.Ratings))])
		}
		if _, werr := io.WriteString(e.Out, strings.TrimPrefix(out, "\n")); werr != nil {
			return werr
		}
		return err
	})
	cmd := &cobra.Command{
		Use:   "wrapi",
		Short: "The WrAPI lane: research and chores on sandboxed free web AIs",
		Long: "Queue tasks with a lane tag (wrapi_lane.tags: research, chore, chores, via-wrapi) and the daily\n" +
			"review run as `wrapi agent` runs in a fresh sandboxed directory, with their own cap (default 4)\n" +
			"and outside the Claude budget. A finished run goes back to the Claude lane tagged `verify`; a\n" +
			"failed one retries on the best ranked driver not used yet, after 3 runs Claude takes the task.\n" +
			"Without a subcommand it prints the lane status (docs/agentic-autopilot.md, \"WrAPI lane\").",
		Example: "  agentic autopilot wrapi\n  agentic autopilot wrapi rate mercury quality 7 \"sources check out\"\n" +
			"  agentic autopilot wrapi errors -n 5 --driver mercury\n  agentic autopilot wrapi clean T-0042",
		Args: cobra.NoArgs,
		RunE: status,
	}
	cmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Lane runs, queue and the best rated drivers", Args: cobra.NoArgs, RunE: status},
		apWrapiRatings(e), apWrapiErrors(e), apWrapiRate(e), apWrapiClean(e),
		&cobra.Command{Use: "stop", Short: "Pause the lane (running runs finish)", Args: cobra.NoArgs,
			RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, _ []string) error {
				if err := ap.SetLane(false); err != nil {
					return err
				}
				return say(e, "wrapi lane: paused")
			})},
		&cobra.Command{Use: "start", Short: "Resume the lane (also clears its fast-failure count)", Args: cobra.NoArgs,
			RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, _ []string) error {
				if err := ap.SetLane(true); err != nil {
					return err
				}
				return say(e, "wrapi lane: on")
			})},
		&cobra.Command{Use: "max [N]", Short: "Show or set the lane cap", Args: cobra.MaximumNArgs(1),
			RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, a []string) error {
				if len(a) == 1 {
					n, err := strconv.Atoi(a[0])
					if err != nil {
						return fmt.Errorf("max: %q is not a number", a[0])
					}
					if err := ap.SetLaneMax(n); err != nil {
						return err
					}
				}
				return say(e, "wrapi lane cap: %d", ap.LaneMax())
			})},
	)
	return cmd
}

func apWrapiRatings(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "ratings",
		Short: "Every driver: requests, errors, rho, metrics (EMA in -10..10), best first",
		Args:  cobra.NoArgs,
		RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, _ []string) error {
			rs := ap.Ratings()
			if e.JSON {
				return e.PrintJSON(rs)
			}
			_, err := io.WriteString(e.Out, autopilot.RenderRatings(rs))
			return err
		}),
	}
}

func apWrapiErrors(e *Env) *cobra.Command {
	var n int
	var drv string
	cmd := &cobra.Command{
		Use:   "errors",
		Short: "The last entries of the error journal (errors.jsonl), one line each",
		Args:  cobra.NoArgs,
		RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, _ []string) error {
			es := ap.LaneErrors(n, drv)
			if e.JSON {
				return e.PrintJSON(es)
			}
			for _, x := range es {
				if err := say(e, "%s  %-12s %-8s %s  %s", x.TS, x.Driver, x.Task, x.Run, strings.TrimSpace(x.Error)); err != nil {
					return err
				}
			}
			return nil
		}),
	}
	cmd.Flags().IntVarP(&n, "n", "n", 20, "number of entries")
	cmd.Flags().StringVar(&drv, "driver", "", "only this driver")
	return cmd
}

func apWrapiRate(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "rate DRIVER METRIC SCORE [why]",
		Short: "Rate a driver after verifying its work (METRIC: " + strings.Join(autopilot.Metrics, " ") + "; SCORE -10..10)",
		Long: "One EMA step: n+1, alpha = clamp(1/(n+1), 0.02, 0.2); for a score above the value alpha is\n" +
			"multiplied by 1/(1+max(0, rho-1)), rho = the driver's errors per request over the pool's.",
		Example: "  agentic autopilot wrapi rate mercury quality 7 \"sources check out\"",
		Args:    cobra.MinimumNArgs(3),
		ValidArgsFunction: func(_ *cobra.Command, a []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(a) == 1 {
				return autopilot.Metrics, cobra.ShellCompDirectiveNoFileComp
			}
			return nil, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: withAutopilot(func(_ *cobra.Command, ap *autopilot.Engine, a []string) error {
			s, err := strconv.Atoi(a[2])
			if err != nil {
				return fmt.Errorf("score %q is not a whole number", a[2])
			}
			v, err := ap.Rate(a[0], a[1], s, strings.Join(a[3:], " "))
			if err != nil {
				return err
			}
			return say(e, "%s %s → %.2f", a[0], a[1], v)
		}),
	}
}

func apWrapiClean(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "clean ID",
		Short: "Remove the dirs and worktrees of a task's ended lane runs (after the review; branches stay)",
		Args:  cobra.ExactArgs(1),
		RunE: withAutopilot(func(cmd *cobra.Command, ap *autopilot.Engine, a []string) error {
			gone, err := ap.Clean(cmd.Context(), a[0])
			for _, d := range gone {
				if werr := say(e, "removed %s", d); werr != nil {
					return werr
				}
			}
			return err
		}),
	}
}
