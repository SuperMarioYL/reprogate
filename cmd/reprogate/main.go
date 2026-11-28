// Command reprogate runs a bug report's own reproducer in a pinned, networkless
// container and returns REPRODUCED or NO-REPRO. It owns no server and no state
// beyond the verdict it writes.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/SuperMarioYL/reprogate/internal/cli"
)

// version is replaced at release time with the tag being shipped.
var version = "dev"

func main() {
	root := newRootCmd()
	root.SetOut(os.Stdout)
	root.SetErr(os.Stderr)
	if err := root.Execute(); err != nil {
		var exit *cli.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.Code)
		}
		fmt.Fprintln(os.Stderr, "reprogate:", err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "reprogate",
		Short: "Run a report's reproducer before a maintainer reads it",
		Long: "ReproGate executes the reproducer a bug report ships with, against the\n" +
			"reported commit and a control commit, inside a digest-pinned container with\n" +
			"no network, and writes a verdict a maintainer can trust in one line.",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(cli.NewInitCmd(version), cli.NewJudgeCmd())

	// verify lands with the signature in a later stage; until then it must not
	// look like a successful check.
	root.AddCommand(&cobra.Command{
		Use:   "verify",
		Short: "Check a verdict file's signature and recorded digests",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return fmt.Errorf("%s: no handler in this build", cmd.Name())
		},
	})
	return root
}
