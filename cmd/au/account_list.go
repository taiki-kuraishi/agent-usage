package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/taiki-kuraishi/agent-usage/internal/config"
)

// newAccountListCmd は登録したアカウントを provider と名前の順に、dir か key を登録済みとだけ並べる au account list を返す。
func newAccountListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the registered accounts with their dirs, without API keys",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := config.Path()
			if err != nil {
				return err
			}
			accounts, err := config.Load(path)
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			for _, provider := range slices.Sorted(maps.Keys(accounts)) {
				for _, name := range slices.Sorted(maps.Keys(accounts[provider])) {
					fmt.Fprintf(w, "%s\t%s\t%s\n", provider, name, cmp.Or(accounts[provider][name].Dir, "API key saved"))
				}
			}
			return w.Flush()
		},
	}
}
