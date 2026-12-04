package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"charm.land/lipgloss/v2"

	"github.com/taiki-kuraishi/agent-usage/internal/usage"
	"github.com/taiki-kuraishi/agent-usage/internal/view"
)

// main は claude・codex・agy・opencode-go の usage を集めて 1 回出す。
// 1. flag を読む
// 2. orca と OpenCode Go の usage を集める
// 3. --json なら JSON を出して終わる
// 4. それ以外は枠と bar の表示を出す
func main() {
	// Step 1: flag を読む
	jsonOut := flag.Bool("json", false, "print the usage as JSON without decoration")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: agent-usage [--json]\n\n"+
			"Shows the usage of claude, codex and agy accounts from `orca account list --json`\n"+
			"and of every OpenCode Go API key set as %s<NAME>.\n\n", usage.KeyEnvPrefix)
		flag.PrintDefaults()
	}
	flag.Parse()

	// Step 2: orca と OpenCode Go の usage を集める
	report := usage.Collect(context.Background(), usage.KeysFromEnv(os.Environ()))
	// Step 3: --json なら JSON を出して終わる
	if *jsonOut {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	// Step 4: それ以外は枠と bar の表示を出す
	if _, err := lipgloss.Println(view.Render(report)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
