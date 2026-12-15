package account

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/taiki-kuraishi/agent-usage/internal/provider/agy"
	"github.com/taiki-kuraishi/agent-usage/internal/provider/claude"
	"github.com/taiki-kuraishi/agent-usage/internal/provider/codex"
)

var providers = []string{"claude", "codex", "agy", "opencode-go"}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// cli は、config の dir を指した公式の CLI でログイン・確認・ログアウトする方法。
type cli struct {
	command               func(ctx context.Context, dir string, args ...string) *exec.Cmd
	login, status, logout []string
	signedIn              func(statusOutput []byte, statusErr error) bool
}

// codex は画面の無い所で localhost の callback に届かないので、device code でログインする
var clis = map[string]cli{
	"claude": {
		command: claude.Command,
		login:   []string{"auth", "login"},
		status:  []string{"auth", "status", "--json"},
		logout:  []string{"auth", "logout"},
		signedIn: func(out []byte, _ error) bool {
			var status struct {
				LoggedIn bool `json:"loggedIn"`
			}
			return json.Unmarshal(out, &status) == nil && status.LoggedIn
		},
	},
	"codex": {
		command:  codex.Command,
		login:    []string{"login", "--device-auth"},
		status:   []string{"login", "status"},
		logout:   []string{"logout"},
		signedIn: func(_ []byte, err error) bool { return err == nil },
	},
	"agy": {
		command:  agy.Command,
		login:    []string{"login", "--no-browser"},
		status:   []string{"login", "--status"},
		logout:   []string{"logout"},
		signedIn: func(_ []byte, err error) bool { return err == nil },
	},
}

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

// accountDir は au が provider の name のために作る config の dir を、config.json の path の隣に返す。
func accountDir(path, provider, name string) string {
	return filepath.Join(filepath.Dir(path), provider, name)
}

// attach は c を au の入出力につないで動かす。
func attach(cmd *cobra.Command, c *exec.Cmd) error {
	c.Stdin, c.Stdout, c.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	return c.Run()
}

// holdInterrupt は Ctrl-C で au が止まらないようにし、元に戻す関数を返す。
// Ctrl-C は端末から子 process にも届くので、au は子の終わりを待ち、dir と登録の後始末を終えてから戻る
func holdInterrupt() func() {
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	return func() { signal.Stop(interrupt) }
}
