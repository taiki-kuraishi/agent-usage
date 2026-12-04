package main

import (
	"context"
	"encoding/json"
	"os"

	"charm.land/fang/v2"
	"charm.land/lipgloss/v2"
	"github.com/spf13/cobra"

	"github.com/taiki-kuraishi/agent-usage/internal/usage"
	"github.com/taiki-kuraishi/agent-usage/internal/view"
)

func main() {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "agent-usage",
		Short: "Show the usage of claude, codex, agy and OpenCode Go accounts",
		Long: "Shows the usage of claude, codex and agy accounts from `orca account list --json`\n" +
			"and of every OpenCode Go API key set as " + usage.KeyEnvPrefix + "<NAME>.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd.Context(), jsonOut) },
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print the usage as JSON without decoration")
	if err := fang.Execute(context.Background(), cmd); err != nil {
		os.Exit(1)
	}
}

// run は claude・codex・agy・opencode-go の usage を集めて出す。
// 1. orca と OpenCode Go の usage を集める
// 2. --json なら JSON を出して終わる
// 3. それ以外は枠と bar の表示を出す
func run(ctx context.Context, jsonOut bool) error {
	// Step 1: orca と OpenCode Go の usage を集める
	report := usage.Collect(ctx, usage.KeysFromEnv(os.Environ()))

	// Step 2: --json なら JSON を出して終わる
	if jsonOut {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}

	// Step 3: それ以外は枠と bar の表示を出す
	_, err := lipgloss.Println(view.Render(report))
	return err
}
