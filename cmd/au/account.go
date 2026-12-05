package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/taiki-kuraishi/agent-usage/internal/provider/opencodego"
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

// newAccountAddCmd はアカウントを登録する au account add を返す。
// 1. provider と名前を確かめ、名前は小文字にする
// 2. claude と codex は DIR を、opencode-go は DIR が無いことを確かめる
// 3. 登録済みのアカウントを読み、壊れていれば key を聞く前に止まる
// 4. claude と codex は DIR を絶対 path にし、dir でなければ止まる
// 5. opencode-go は key を読む
// 6. 同じ名前があれば置き換えて保存する
func newAccountAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <PROVIDER> <NAME> [DIR]",
		Short: "Register an account, replacing the one with the same name",
		Long: "Registers an account under NAME (lowercased), replacing the one with the same name.\n" +
			"claude and codex take the config dir of the account (CLAUDE_CONFIG_DIR, CODEX_HOME) as DIR.\n" +
			"opencode-go takes no DIR, and asks for the API key without echo on a terminal and reads it from stdin otherwise.\n" +
			"When " + opencodego.KeyEnvPrefix + "<NAME> is also set, au uses the environment variable instead of the saved key.",
		Example: "  au account add claude work ~/.claude-work\n" +
			"  au account add codex work ~/.codex-work\n" +
			"  au account add opencode-go work",
		Args: cobra.RangeArgs(2, 3),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
			if len(args) == 2 && args[0] != "opencode-go" {
				return nil, cobra.ShellCompDirectiveFilterDirs
			}
			return completeAccountProvider(cmd, args, toComplete)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// Step 1: provider と名前を確かめ、名前は小文字にする
			provider, name := args[0], strings.ToLower(args[1])
			if err := checkAccount(provider, name); err != nil {
				return err
			}

			// Step 2: claude と codex は DIR を、opencode-go は DIR が無いことを確かめる
			var dir string
			if len(args) == 3 {
				dir = args[2]
			}
			switch hasKey := provider == "opencode-go"; {
			case hasKey && dir != "":
				return errors.New("no DIR for opencode-go; au asks for the API key")
			case !hasKey && dir == "":
				return fmt.Errorf("give the config dir of the %s account as DIR", provider)
			}

			// Step 3: 登録済みのアカウントを読み、壊れていれば key を聞く前に止まる
			path, err := configPath()
			if err != nil {
				return err
			}
			c, err := loadConfig(path)
			if err != nil {
				return err
			}

			var a account
			if dir != "" {
				// Step 4: claude と codex は DIR を絶対 path にし、dir でなければ止まる
				if a.Dir, err = filepath.Abs(dir); err != nil {
					return err
				}
				if info, err := os.Stat(a.Dir); err != nil || !info.IsDir() {
					return fmt.Errorf("no directory at %s", a.Dir)
				}
			} else {
				// Step 5: opencode-go は key を読む
				if a.Key, err = readKey(cmd); err != nil {
					return err
				}
			}

			// Step 6: 同じ名前があれば置き換えて保存する
			if c[provider] == nil {
				c[provider] = map[string]account{}
			}
			c[provider][name] = a
			if err := c.save(path); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "saved %s account %s in %s\n", provider, name, path)
			return err
		},
	}
}

// newAccountListCmd は登録したアカウントを provider と名前の順に、dir か key を登録済みとだけ並べる au account list を返す。
func newAccountListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the registered accounts with their dirs, without API keys",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := configPath()
			if err != nil {
				return err
			}
			c, err := loadConfig(path)
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			for _, provider := range slices.Sorted(maps.Keys(c)) {
				for _, name := range slices.Sorted(maps.Keys(c[provider])) {
					fmt.Fprintf(w, "%s\t%s\t%s\n", provider, name, cmp.Or(c[provider][name].Dir, "API key saved"))
				}
			}
			return w.Flush()
		},
	}
}

// newAccountRemoveCmd は登録したアカウントを消す au account remove を返す。
// 1. provider と名前を確かめ、名前は小文字にする
// 2. 登録されていない名前なら、そう返す
// 3. アカウントを消し、provider のアカウントが無くなれば provider ごと消して保存する
func newAccountRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "remove <PROVIDER> <NAME>",
		Short:             "Remove a registered account",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeAccountProvider,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Step 1: provider と名前を確かめ、名前は小文字にする
			provider, name := args[0], strings.ToLower(args[1])
			if err := checkAccount(provider, name); err != nil {
				return err
			}
			path, err := configPath()
			if err != nil {
				return err
			}
			c, err := loadConfig(path)
			if err != nil {
				return err
			}

			// Step 2: 登録されていない名前なら、そう返す
			if _, ok := c[provider][name]; !ok {
				return fmt.Errorf("no %s account named %s in %s", provider, name, path)
			}

			// Step 3: アカウントを消し、provider のアカウントが無くなれば provider ごと消して保存する
			delete(c[provider], name)
			if len(c[provider]) == 0 {
				delete(c, provider)
			}
			if err := c.save(path); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "removed %s account %s from %s\n", provider, name, path)
			return err
		},
	}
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

// readKey は API key を、terminal なら echo せずに聞き、それ以外は stdin から読む。
// 1. stdin が terminal なら、prompt を stderr に出して echo せずに読む
// 2. それ以外は stdin を最後まで読む
// 3. 前後の空白を除き、空か、空白を含めば key として使えないと返す
func readKey(cmd *cobra.Command) (string, error) {
	var b []byte
	var err error
	in := cmd.InOrStdin()
	if f, ok := in.(*os.File); ok && term.IsTerminal(f.Fd()) {
		// Step 1: stdin が terminal なら、prompt を stderr に出して echo せずに読む
		fmt.Fprint(cmd.ErrOrStderr(), "OpenCode Go API key: ")
		b, err = readPassword(f.Fd())
		fmt.Fprintln(cmd.ErrOrStderr())
	} else {
		// Step 2: それ以外は stdin を最後まで読む
		b, err = io.ReadAll(in)
	}
	if err != nil {
		return "", err
	}

	// Step 3: 前後の空白を除き、空か、空白を含めば key として使えないと返す
	key := strings.TrimSpace(string(b))
	switch {
	case key == "":
		return "", errors.New("no API key given")
	case strings.ContainsAny(key, " \t\r\n"):
		return "", errors.New("the API key must be one line without spaces")
	}
	return key, nil
}

// readPassword は terminal から echo せずに 1 行読む。
// Ctrl-C で終わると term.ReadPassword の defer が走らず echo が切れたまま残るので、signal を受けたら端末を戻してから終わる
func readPassword(fd uintptr) ([]byte, error) {
	state, err := term.GetState(fd)
	if err != nil {
		return nil, err
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer close(interrupt)
	defer signal.Stop(interrupt)
	go func() {
		if _, ok := <-interrupt; ok {
			_ = term.Restore(fd, state)
			os.Exit(130)
		}
	}()
	return term.ReadPassword(fd)
}

// opencodeKeys は登録した key と環境変数の key を、名前の順に返す。
// 環境変数を file より優先し、file を書き換えずに一度だけ別の key で試せるようにする
func opencodeKeys(saved map[string]account, environ []string) []opencodego.Key {
	byName := map[string]string{}
	for name, a := range saved {
		byName[name] = a.Key
	}
	for _, k := range opencodego.KeysFromEnv(environ) {
		byName[k.Name] = k.Value
	}
	keys := make([]opencodego.Key, 0, len(byName))
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		keys = append(keys, opencodego.Key{Name: name, Value: byName[name]})
	}
	return keys
}
