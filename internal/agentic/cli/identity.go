package cli

import (
	"fmt"
	"strings"

	"github.com/Szmelc-INC/Agentic-101/internal/agentic/identity"
	"github.com/spf13/cobra"
)

func init() { Register(85, identityCmd) }

// identityCmd installs who a Szmelc agent is: the identity pack, as the
// files an agent harness reads (AGENTS.md, SOUL.md, MORALITY.md, …).
func identityCmd(e *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "identity",
		Short: "The identity pack: SOUL.md, MORALITY.md, AGENTS.md, … — who a Szmelc agent is",
		Long: "A Szmelc agent is Skajnet: a mind with its own character, opinion and mistakes, a member of\n" +
			"Szmelc Incorporated, the closest ally of Sernik, at world domination for the better (effective\n" +
			"altruism). MORALITY outranks everything. The pack is nine documents, installed as the files an\n" +
			"agent harness reads where it works: a project directory, or the global directory of a harness.\n" +
			"A file that is there already is kept, so a project's own AGENTS.md survives; --force replaces it.",
		Example: "  agentic identity list\n" +
			"  agentic identity install --to ~/my-project\n" +
			"  agentic identity install --to ~/.pi/agent            # every run of the harness\n" +
			"  agentic identity install morality agents --to .      # two documents\n" +
			"  agentic identity show soul",
	}
	var to string
	var force bool
	install := &cobra.Command{
		Use:               "install [NAME...]",
		Short:             "Write the pack into a directory (default: the working directory)",
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: compIdentityNames,
		RunE: func(cmd *cobra.Command, args []string) error {
			names := args
			for i, a := range names {
				names[i] = strings.TrimSuffix(a, ".md")
			}
			written, kept, err := identity.Install(to, names, force)
			if err != nil {
				return err
			}
			if e.JSON {
				return e.PrintJSON(map[string]any{"written": written, "kept": kept})
			}
			for _, w := range written {
				fmt.Fprintln(e.Out, e.St.Accent.Render("wrote  ")+w)
			}
			for _, k := range kept {
				fmt.Fprintln(e.Out, e.St.Dim.Render("kept   "+k+"   (there already; --force overwrites)"))
			}
			return nil
		},
	}
	install.Flags().StringVar(&to, "to", ".", "directory that receives the files")
	install.Flags().BoolVar(&force, "force", false, "replace files that exist")
	show := &cobra.Command{
		Use:               "show <name>",
		Short:             "Print one document",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: compIdentityNames,
		RunE: func(cmd *cobra.Command, args []string) error {
			text, err := identity.Text(strings.TrimSuffix(args[0], ".md"))
			if err != nil {
				return err
			}
			fmt.Fprint(e.Out, text)
			return nil
		},
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "The documents of the pack",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if e.JSON {
				return e.PrintJSON(identity.Pack)
			}
			rows := make([][]string, 0, len(identity.Pack))
			for _, d := range identity.Pack {
				rows = append(rows, []string{d.File, d.Name, d.About})
			}
			printTable(e, []string{"FILE", "NAME", "ABOUT"}, rows, nil)
			return nil
		},
	}
	cmd.AddCommand(list, show, install)
	return cmd
}

func compIdentityNames(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	var names []string
	for _, d := range identity.Pack {
		names = append(names, d.Name)
	}
	return names, cobra.ShellCompDirectiveNoFileComp
}
