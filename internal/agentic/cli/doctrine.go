package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/doctrine"
	"github.com/spf13/cobra"
)

func init() { Register(86, doctrineCmd) }

// doctrineCmd renders how an agent works and installs it as a managed block.
func doctrineCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "doctrine",
		Short: "How an agent works: atomic ops, rapid, WrAPI hand-off, done — one text per harness",
		Long: "One canonical text on how an agent works, rendered for the harness that reads it:\n" +
			"  claude       short block for a CLAUDE.md that is loaded every session\n" +
			"  agents       full AGENTS.md (Codex, wrapi agent, …)\n" +
			"  szmelc-code  the full text plus the rules a small local model needs\n" +
			"install keeps it as a block between markers; the rest of the file is never touched.",
		Example: "  agentic doctrine show --for claude\n" +
			"  agentic doctrine install ./AGENTS.md\n" +
			"  agentic doctrine install ./AGENTS.md --check   # exit 1 when missing or stale",
	}
	var target string
	addFor := func(c *cobra.Command, def, usage string) {
		c.Flags().StringVar(&target, "for", def, usage)
		_ = c.RegisterFlagCompletionFunc("for", cobra.FixedCompletions(doctrine.Targets, cobra.ShellCompDirectiveNoFileComp))
	}
	names := strings.Join(doctrine.Targets, ", ")

	show := &cobra.Command{
		Use:   "show",
		Short: "Print the doctrine for a harness",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			text, err := doctrine.Render(target)
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(map[string]string{"for": target, "text": text})
			}
			fmt.Fprint(e.Out, text)
			return nil
		},
	}
	addFor(show, "agents", "harness: "+names)

	var check bool
	install := &cobra.Command{
		Use:   "install FILE",
		Short: "Write the doctrine into FILE as a managed block, or refresh the block",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			path, t := args[0], target
			if t == "" {
				t = doctrine.TargetFor(path)
			}
			changed, err := doctrine.Install(path, t, check)
			if err != nil {
				return err
			}
			if e.JSON {
				if err := e.PrintJSON(map[string]any{"file": path, "for": t, "changed": changed, "check": check}); err != nil {
					return err
				}
			} else if !check || !changed {
				word := "current"
				if changed {
					word = "wrote  "
				}
				fmt.Fprintln(e.Out, e.St.Accent.Render(word)+" "+path+" ("+t+")")
			}
			if check && changed {
				return ExitError{Code: 1, Err: errors.New(path + ": doctrine block missing or stale")}
			}
			return nil
		},
	}
	addFor(install, "", "harness: "+names+" (default: claude for CLAUDE*, else agents)")
	install.Flags().BoolVar(&check, "check", false, "write nothing; exit 1 when the block is missing or stale")

	cmd.AddCommand(show, install)
	return cmd
}
