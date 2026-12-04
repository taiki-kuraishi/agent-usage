package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/taiki-kuraishi/agent-usage/internal/config"
)

// newAccountRemoveCmd は登録したアカウントを消す au account remove を返す。
// 1. provider と名前を確かめ、名前は小文字にする
// 2. アカウントを消し、登録されていない名前なら、そう返す
// 3. 消した後の一覧を保存する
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
			path, err := config.Path()
			if err != nil {
				return err
			}
			accounts, err := config.Load(path)
			if err != nil {
				return err
			}

			// Step 2: アカウントを消し、登録されていない名前なら、そう返す
			if !accounts.Remove(provider, name) {
				return fmt.Errorf("no %s account named %s in %s", provider, name, path)
			}

			// Step 3: 消した後の一覧を保存する
			if err := accounts.Save(path); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "removed %s account %s from %s\n", provider, name, path)
			return err
		},
	}
}
