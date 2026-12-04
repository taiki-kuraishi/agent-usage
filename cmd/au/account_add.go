package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/taiki-kuraishi/agent-usage/internal/config"
	"github.com/taiki-kuraishi/agent-usage/internal/provider/opencodego"
)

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
			path, err := config.Path()
			if err != nil {
				return err
			}
			accounts, err := config.Load(path)
			if err != nil {
				return err
			}

			var account config.Account
			if dir != "" {
				// Step 4: claude と codex は DIR を絶対 path にし、dir でなければ止まる
				if account.Dir, err = filepath.Abs(dir); err != nil {
					return err
				}
				if info, err := os.Stat(account.Dir); err != nil || !info.IsDir() {
					return fmt.Errorf("no directory at %s", account.Dir)
				}
			} else {
				// Step 5: opencode-go は key を読む
				if account.Key, err = readKey(cmd); err != nil {
					return err
				}
			}

			// Step 6: 同じ名前があれば置き換えて保存する
			accounts.Set(provider, name, account)
			if err := accounts.Save(path); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "saved %s account %s in %s\n", provider, name, path)
			return err
		},
	}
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
