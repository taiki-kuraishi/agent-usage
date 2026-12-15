package account

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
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
	cmd := NewCmd()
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

// fakeCLI は PATH の先頭に、受けた引数と config の dir と ANTHROPIC_API_KEY を log に 1 行ずつ書いてから、cases の case 文で動く偽の name を置き、log を読む関数を返す。
func fakeCLI(t *testing.T, name, cases string) func() string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	script := "#!/bin/sh\n" +
		`echo "$* in $CLAUDE_CONFIG_DIR$CODEX_HOME key=${ANTHROPIC_API_KEY-}" >>"` + log + "\"\n" +
		"case \"$*\" in\n" + cases + "\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	return func() string {
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

// fakeAgyCLI は PATH の先頭に、受けた引数と HOME を log に 1 行ずつ書いてから、cases の case 文で動く偽の agy を置き、log を読む関数を返す。
func fakeAgyCLI(t *testing.T, cases string) func() string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	script := "#!/bin/sh\n" +
		`echo "$* in $HOME" >>"` + log + "\"\n" +
		"case \"$*\" in\n" + cases + "\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

// agySignIn は、login --no-browser で token を file に置き、login --status で実物と同じくその有無で終了の状態を返す偽の agy の case 文。
const agySignIn = `"login --no-browser") mkdir -p "$HOME/.gemini/antigravity-cli" && touch "$HOME/.gemini/antigravity-cli/antigravity-oauth-token" ;;
"login --status") [ -e "$HOME/.gemini/antigravity-cli/antigravity-oauth-token" ] || exit 1 ;;`

// claudeSignIn は、auth login で .credentials.json を作り、auth status で実物と同じくその有無を loggedIn と終了の状態で返す偽の claude の case 文。
const claudeSignIn = `"auth login") touch "$CLAUDE_CONFIG_DIR/.credentials.json" ;;
"auth status --json") if [ -e "$CLAUDE_CONFIG_DIR/.credentials.json" ]; then echo '{"loggedIn":true}'; else echo '{"loggedIn":false}'; exit 1; fi ;;`

// mkdir は dir を作り、中に file を 1 つ置いて、その path を返す。
func mkdir(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, ".credentials.json")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// exists は path に file か dir があるかを返す。
func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}
