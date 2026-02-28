package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func (a *App) newHelpCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "help",
		Short: "Show explicit command guide",
		Long:  "Shows detailed explanations for each apilot command and when to use them.",
		Run: func(_ *cobra.Command, _ []string) {
			fmt.Println("apilot command guide")
			fmt.Println()
			fmt.Println("init")
			fmt.Println("  Scans your codebase routes, selects a Postman workspace, creates a collection,")
			fmt.Println("  bootstraps request items, and saves state to .apilot/state.json.")
			fmt.Println("  Use this first in every project.")
			fmt.Println("  Example: apilot init")
			fmt.Println()
			fmt.Println("watch")
			fmt.Println("  Starts realtime watch mode for supported source files (.go, .js, .ts, .py).")
			fmt.Println("  On each route change, apilot extracts routes, diffs changes, classifies")
			fmt.Println("  breaking impact, syncs Postman, and stores history in Neo4j.")
			fmt.Println("  Example: apilot watch")
			fmt.Println()
			fmt.Println("sync")
			fmt.Println("  Runs a one-time full rescan and sync pass without staying in watch mode.")
			fmt.Println("  Useful when you made many changes and want to sync once at the end.")
			fmt.Println("  Example: apilot sync")
			fmt.Println()
			fmt.Println("diff")
			fmt.Println("  Prints pending unsynced changes kept in .apilot/pending.json,")
			fmt.Println("  useful if some sync calls failed and need retry visibility.")
			fmt.Println("  Example: apilot diff")
			fmt.Println()
			fmt.Println("history")
			fmt.Println("  Reads API change timeline from Neo4j and prints chronological history")
			fmt.Println("  with breaking/non-breaking context.")
			fmt.Println("  Example: apilot history")
			fmt.Println()
			fmt.Println("Tip: set POSTMAN_WORKSPACE_NAME in .env to skip workspace prompts during init.")
			fmt.Println("Tip: switch extractor without code changes using AI_EXTRACTOR_PROVIDER=openai|pioneer.")
		},
	}
}
