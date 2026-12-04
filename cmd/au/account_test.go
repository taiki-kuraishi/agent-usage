package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taiki-kuraishi/agent-usage/internal/config"
)

// isolate は設定の dir を一時 dir にし、config.json の path を返す。
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	return filepath.Join(dir, "agent-usage", "config.json")
}

// runAccount は au account に args と stdin を渡して動かし、stdout とエラーを返す。
func runAccount(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	cmd := newAccountCmd()
	cmd.SetArgs(args)
	cmd.SetIn(strings.NewReader(stdin))
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	err := cmd.Execute()
	return out.String(), err
}

func save(t *testing.T, path string, accounts config.Accounts) {
	t.Helper()
	if err := accounts.Save(path); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, path string) config.Accounts {
	t.Helper()
	accounts, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return accounts
}
