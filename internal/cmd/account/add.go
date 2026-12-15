package account

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/taiki-kuraishi/agent-usage/internal/config"
)

// newAddCmd はアカウントを登録する au account add を返す。
// 1. provider と名前を確かめ、名前は小文字にする
// 2. DIR が空か、opencode-go か agy に DIR が付いていれば止まる
// 3. 登録済みのアカウントを読み、壊れていれば key を聞く前に止まる
// 4. DIR があれば、絶対 path にし、dir でなければ止まる
// 5. opencode-go は key を読む
// 6. DIR の無い claude・codex・agy は、au の dir で公式の CLI にログインしてもらう
// 7. 保存の直前に読み直し、同じ名前があれば置き換えて保存する
func newAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <PROVIDER> <NAME> [DIR]",
		Short: "Sign in to an account or register its dir, replacing the one with the same name",
		Long: "Registers an account under NAME (lowercased), replacing the one with the same name.\n" +
			"claude, codex and agy without DIR sign in with the official CLI (claude auth login, codex login --device-auth, agy login --no-browser)\n" +
			"in a dir au makes at $XDG_CONFIG_HOME/agent-usage/PROVIDER/NAME (~/.config/agent-usage/... when XDG_CONFIG_HOME is unset),\n" +
			"and are registered once signed in. Adding the same NAME again signs in again in the dir au made.\n" +
			"claude and codex with DIR register the config dir of the account (CLAUDE_CONFIG_DIR, CODEX_HOME) without signing in.\n" +
			"agy and opencode-go take no DIR. opencode-go asks for the API key without echo on a terminal and reads it from stdin otherwise.",
		Example: "  au account add claude work\n" +
			"  au account add codex work\n" +
			"  au account add agy work\n" +
			"  au account add claude orca ~/.claude-orca\n" +
			"  au account add opencode-go work",
		Args: cobra.RangeArgs(2, 3),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
			if len(args) == 2 && args[0] != "opencode-go" && args[0] != "agy" {
				return nil, cobra.ShellCompDirectiveFilterDirs
			}
			return completeProvider(cmd, args, toComplete)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// Step 1: provider と名前を確かめ、名前は小文字にする
			provider, name := args[0], strings.ToLower(args[1])
			if err := checkAccount(provider, name); err != nil {
				return err
			}

			// Step 2: DIR が空か、opencode-go か agy に DIR が付いていれば止まる
			var dir string
			if len(args) == 3 {
				dir = args[2]
			}
			switch {
			case provider == "opencode-go" && dir != "":
				return errors.New("no DIR for opencode-go; au asks for the API key")
			case provider == "agy" && dir != "":
				return errors.New("no DIR for agy; au signs in with agy login")
			case provider != "opencode-go" && provider != "agy" && len(args) == 3 && dir == "":
				return fmt.Errorf("give the config dir of the %s account as DIR, or leave DIR out to sign in", provider)
			}

			// Step 3: 登録済みのアカウントを読み、壊れていれば key を聞く前に止まる
			path, err := config.Path()
			if err != nil {
				return err
			}
			if _, err := config.Load(path); err != nil {
				return err
			}

			var account config.Account
			switch {
			case dir != "":
				// Step 4: DIR があれば、絶対 path にし、dir でなければ止まる
				if account.Dir, err = filepath.Abs(dir); err != nil {
					return err
				}
				if info, err := os.Stat(account.Dir); err != nil || !info.IsDir() {
					return fmt.Errorf("no directory at %s", account.Dir)
				}
			case provider == "opencode-go":
				// Step 5: opencode-go は key を読む
				if account.Key, err = readKey(cmd); err != nil {
					return err
				}
			default:
				// Step 6: DIR の無い claude・codex・agy は、au の dir で公式の CLI にログインしてもらう
				account.Dir = accountDir(path, provider, name)
				if err := login(cmd, provider, name, account.Dir); err != nil {
					return err
				}
			}

			// Step 7: 保存の直前に読み直し、同じ名前があれば置き換えて保存する
			// ログインは数分かかり得るので、その間に別の au が書いた登録を古い一覧で消さないよう読み直す
			accounts, err := config.Load(path)
			if err != nil {
				return err
			}
			accounts.Set(provider, name, account)
			if err := accounts.Save(path); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "saved %s account %s in %s\n", provider, name, path)
			return err
		},
	}
}

// login は dir で provider の公式の CLI にログインしてもらい、ログインできたかを確かめる。
// 前の add の残りや再ログインの dir は消さないよう、失敗したときに消すのは今回作った dir だけにする
// 1. dir を本人だけが使える権限で用意し、無ければ作る
// 2. 公式の CLI のログインを、au の入出力につないで動かす
// 3. ログインできたかを公式の CLI に聞き、できていなければ止まる
func login(cmd *cobra.Command, provider, name, dir string) (err error) {
	defer holdInterrupt()()
	c := clis[provider]

	// Step 1: dir を本人だけが使える権限で用意し、無ければ作る
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	err = os.Mkdir(dir, 0o700)
	if err == nil {
		defer func() {
			if err != nil {
				err = errors.Join(err, os.RemoveAll(dir))
			}
		}()
	} else if !errors.Is(err, fs.ErrExist) {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}

	// Step 2: 公式の CLI のログインを、au の入出力につないで動かす
	if err := attach(cmd, c.command(cmd.Context(), dir, c.login...)); err != nil {
		return fmt.Errorf("%s sign-in failed: %w", provider, err)
	}

	// Step 3: ログインできたかを公式の CLI に聞き、できていなければ止まる
	ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
	defer cancel()
	if !c.signedIn(c.command(ctx, dir, c.status...).Output()) {
		return fmt.Errorf("the %s sign-in has not finished; run au account add %s %s again", provider, provider, name)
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
