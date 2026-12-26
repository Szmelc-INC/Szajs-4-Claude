package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"syscall"

	"github.com/spf13/cobra"
)

func init() { Register(92, wrapiCmd) }

// wrapiCmd hands everything to the wrapi binary, --help included.
func wrapiCmd(e *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "wrapi [ARGS...]",
		Short: "Free web AIs as workers: runs wrapi, with no step limit for `agent`",
		Long: "Runs the wrapi binary ($WRAPI_BIN, else wrapi on PATH) with the same arguments, input,\n" +
			"output and exit code. One default differs: `agentic wrapi agent` has no step limit\n" +
			"(--steps 0; plain wrapi stops after 30 replies). A --steps of your own wins.",
		Example: "  agentic wrapi agent -C ./repo \"fix the failing tests\"\n" +
			"  agentic wrapi agent start -C ./repo \"document every package\"\n" +
			"  agentic wrapi digest big.log -q \"what failed first?\"",
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			bin := os.Getenv("WRAPI_BIN")
			if bin == "" {
				bin = "wrapi"
			}
			path, err := exec.LookPath(bin)
			if err != nil {
				return fmt.Errorf("wrapi not found (install it: https://github.com/Szmelc-INC/WrAPI, or set WRAPI_BIN): %w", err)
			}
			c := exec.Command(path, wrapiArgs(args)...)
			c.Stdin, c.Stdout, c.Stderr = cmd.InOrStdin(), e.Out, e.Err
			return runForeground(c)
		},
	}
}

// wrapiArgs lifts the step limit of `wrapi agent`. The flag goes first, so a
// later --steps of the caller wins, and before any "--". A lone --help becomes
// `help`, which is how wrapi spells it at the top level.
func wrapiArgs(args []string) []string {
	switch {
	case len(args) == 0:
		return args
	case args[0] == "agent":
		return slices.Concat([]string{"agent", "--steps", "0"}, args[1:])
	case args[0] == "--help" || args[0] == "-h":
		return slices.Concat([]string{"help"}, args[1:])
	}
	return args
}

// runForeground runs c as if it were this process: Ctrl-C reaches it through
// the terminal and is left to it, SIGTERM is passed on, its exit code is ours.
func runForeground(c *exec.Cmd) error {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case s := <-sigs:
				if s != os.Interrupt {
					_ = c.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()
	err := c.Wait()
	var x *exec.ExitError
	if errors.As(err, &x) {
		if code := x.ExitCode(); code > 0 {
			return ExitError{Code: code}
		}
		return ExitError{Code: 1, Err: fmt.Errorf("wrapi: %w", err)} // ended by a signal
	}
	return err
}
