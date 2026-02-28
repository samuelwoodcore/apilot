package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"apilot/config"
)

func (a *App) RootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:          "apilot",
		Short:        "Autonomous API documentation agent",
		SilenceUsage: true,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			loaded, err := config.Load()
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			a.cfg = loaded
			return nil
		},
	}

	root.AddCommand(
		a.newInitCmd(),
		a.newWatchCmd(),
		a.newSyncCmd(),
		a.newDiffCmd(),
		a.newHistoryCmd(),
	)
	root.SetHelpCommand(a.newHelpCmd())
	return root
}
