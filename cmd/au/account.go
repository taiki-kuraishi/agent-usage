package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

var accountProviders = []string{"claude", "codex", "opencode-go"}

var accountName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// newAccountCmd は登録したアカウントを足す・並べる・消す au account を返す。
func newAccountCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "account",
		Short: "Register the accounts au shows",
		Long: "Registers accounts in $XDG_CONFIG_HOME/agent-usage/config.json\n" +
			"(~/.config/agent-usage/config.json when XDG_CONFIG_HOME is unset), readable only by you.",
	}
	cmd.AddCommand(newAccountAddCmd(), newAccountListCmd(), newAccountRemoveCmd())
	return cmd
}

// completeAccountProvider は 1 つ目の引数に provider の名前を補完する。
func completeAccountProvider(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return accountProviders, cobra.ShellCompDirectiveNoFileComp
}

// checkAccount は provider が登録できるもので、名前が使える文字だけでできているかを確かめる。
func checkAccount(provider, name string) error {
	if !slices.Contains(accountProviders, provider) {
		return fmt.Errorf("unknown provider %q; use one of %s", provider, strings.Join(accountProviders, ", "))
	}
	if !accountName.MatchString(name) {
		return fmt.Errorf("invalid name %q; use letters, digits, _ and -, starting with a letter or digit", name)
	}
	return nil
}
