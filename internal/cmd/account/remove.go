package account

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/taiki-kuraishi/agent-usage/internal/config"
)

// newRemoveCmd は登録したアカウントを消す au account remove を返す。
// 1. provider と名前を確かめ、名前は小文字にする
// 2. アカウントを消し、登録されていない名前なら、そう返す
// 3. au が作った dir なら、公式の CLI でログアウトしてから dir を消す
// 4. 消した後の一覧を保存する
func newRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <PROVIDER> <NAME>",
		Short: "Remove a registered account",
		Long: "Removes a registered account.\n" +
			"A claude, codex or agy account in the dir au made is signed out with the official CLI (claude auth logout, codex logout, agy logout),\n" +
			"and its dir is deleted. A dir registered with DIR is kept.",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeRegistered,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Step 1: provider と名前を確かめ、名前は小文字にする
			provider, name := args[0], strings.ToLower(args[1])
			if err := checkAccount(provider, name); err != nil {
				return err
			}
			path, err := config.Path()
			if err != nil {
				return err
			}
			accounts, err := config.Load(path)
			if err != nil {
				return err
			}

			// Step 2: アカウントを消し、登録されていない名前なら、そう返す
			account := accounts[provider][name]
			if !accounts.Remove(provider, name) {
				return fmt.Errorf("no %s account named %s in %s", provider, name, path)
			}

			// Step 3: au が作った dir なら、公式の CLI でログアウトしてから dir を消す
			if c, ok := clis[provider]; ok && account.Dir == accountDir(path, provider, name) {
				defer holdInterrupt()()
				if err := attach(cmd, c.command(cmd.Context(), account.Dir, c.logout...)); err != nil {
					return fmt.Errorf("%s sign-out failed, so the account is kept: %w", provider, err)
				}
				if err := os.RemoveAll(account.Dir); err != nil {
					return err
				}
			}

			// Step 4: 消した後の一覧を保存する
			if err := accounts.Save(path); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "removed %s account %s from %s\n", provider, name, path)
			return err
		},
	}
}

// completeRegistered は 1 つ目の引数に provider を、2 つ目にその provider で登録した名前を補完する。
// 一覧が読めないときは補完を出さない（Tab でエラーを出さない）
func completeRegistered(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) != 1 {
		return completeProvider(cmd, args, toComplete)
	}
	path, err := config.Path()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	accounts, err := config.Load(path)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return slices.Sorted(maps.Keys(accounts[args[0]])), cobra.ShellCompDirectiveNoFileComp
}
