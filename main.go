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

func main() {
	jsonOut := flag.Bool("json", false, "print the usage as JSON without decoration")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: agent-usage [--json]\n\n"+
			"Shows the usage of claude, codex and agy accounts from `orca account list --json`\n"+
			"and of every OpenCode Go API key set as %s<NAME>.\n\n", usage.KeyEnvPrefix)
		flag.PrintDefaults()
	}
	flag.Parse()

	report := usage.Collect(context.Background(), usage.KeysFromEnv(os.Environ()))
	if *jsonOut {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if _, err := lipgloss.Println(view.Render(report)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
