// Command reprogate runs a bug report's own reproducer in a pinned, networkless
// container and returns REPRODUCED or NO-REPRO. It owns no server and no state
// beyond the verdict it writes.
package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// version is replaced at release time with the tag being shipped.
var version = "dev"

func main() {
	root := newRootCmd()
	root.SetOut(os.Stdout)
	root.SetErr(os.Stderr)
	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "reprogate",
		Short: "Run a report's reproducer before a maintainer reads it",
		Long: "ReproGate executes the reproducer a bug report ships with, against the\n" +
			"reported commit and a control commit, inside a digest-pinned container with\n" +
			"no network, and writes a signed verdict a maintainer can trust in one line.",
		Version:      version,
		SilenceUsage: true,
	}
	addPendingCommands(root)
	return root
}

// addPendingCommands wires the CLI surface whose handler packages land in later
// stages. A placeholder must never look like a successful run, so each one
// fails with a non-zero exit instead of doing nothing.
func addPendingCommands(root *cobra.Command) {
	pending := []struct {
		use   string
		short string
	}{
		{"init", "Pin the image and write the repo's gate config, workflow and issue-form text"},
		{"judge", "Run a report's reproducer and write a verdict"},
		{"verify", "Check a verdict file's signature and recorded digests"},
	}
	for _, p := range pending {
		root.AddCommand(&cobra.Command{
			Use:   p.use,
			Short: p.short,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return fmt.Errorf("%s: no handler in this build", cmd.Name())
			},
		})
	}
}
