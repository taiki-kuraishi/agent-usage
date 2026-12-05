package account

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

var providers = []string{"claude", "codex", "opencode-go"}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// NewCmd は登録したアカウントを足す・並べる・消す au account を返す。
func NewCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "account",
		Short: "Register the accounts au shows",
		Long: "Registers accounts in $XDG_CONFIG_HOME/agent-usage/config.json\n" +
			"(~/.config/agent-usage/config.json when XDG_CONFIG_HOME is unset), readable only by you.",
	}
	cmd.AddCommand(newAddCmd(), newListCmd(), newRemoveCmd())
	return cmd
}

// completeProvider は 1 つ目の引数に provider の名前を補完する。
func completeProvider(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return providers, cobra.ShellCompDirectiveNoFileComp
}

// checkAccount は provider が登録できるもので、名前が使える文字だけでできているかを確かめる。
func checkAccount(provider, name string) error {
	if !slices.Contains(providers, provider) {
		return fmt.Errorf("unknown provider %q; use one of %s", provider, strings.Join(providers, ", "))
	}
	if !namePattern.MatchString(name) {
		return fmt.Errorf("invalid name %q; use letters, digits, _ and -, starting with a letter or digit", name)
	}
	return nil
}
