package claude

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fakeClaude は auth status に status を、/usage に usage を返し、呼ばれた CLAUDE_CONFIG_DIR と引数を calls に残す。
func fakeClaude(dir, status, usage string, calls *[]string) Provider {
	return Provider{
		dirs: []string{dir},
		run: func(_ context.Context, configDir string, args ...string) ([]byte, error) {
			*calls = append(*calls, configDir+": "+strings.Join(args, " "))
			if args[0] == "auth" {
				return []byte(status), nil
			}
			return []byte(usage), nil
		},
	}
}

// describe は枠を、時刻の型の違いに左右されない「名前 使用率 リセットの時刻」の文にする。
func describe(windows []report.Window) []string {
	var out []string
	for _, w := range windows {
		at := "-"
		if w.ResetsAt != nil {
			at = w.ResetsAt.UTC().Format(time.RFC3339)
		}
		out = append(out, w.Name+" "+fmt.Sprintf("%.0f", w.UsedPercent)+" "+at)
	}
	return out
}

func TestProviderFetch(t *testing.T) {
	t.Run("Claude Code 2.1.336 の auth status と /usage の出力から、email・max の倍率の plan・5h・weekly・fable weekly の枠を返す", func(t *testing.T) {
		// Arrange
		// usage.jsonl は記録した stream-json から、Claude Code の設定を写した system の行を除いたもの
		var calls []string
		provider := fakeClaude("/home/user/.claude-max", read(t, "testdata/auth-status.json"), read(t, "testdata/usage.jsonl"), &calls)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		account := service.Accounts[0]
		if account.Name != "claude1@example.com" || account.Plan != "max_5x" || account.Error != "" {
			t.Errorf("Fetch() account = %+v, want claude1@example.com · max_5x", account)
		}
		want := []string{"5h 23 2026-12-04T09:00:00Z", "weekly 89 2026-12-05T05:00:00Z", "fable weekly 0 2026-12-05T05:00:00Z"}
		if got := describe(account.Windows); !slices.Equal(got, want) {
			t.Errorf("Fetch() windows = %v, want %v", got, want)
		}
		wantCalls := []string{
			"/home/user/.claude-max: auth status --json",
			`/home/user/.claude-max: -p /usage --output-format stream-json --verbose --no-session-persistence --strict-mcp-config --settings {"disableAllHooks":true}`,
		}
		if !slices.Equal(calls, wantCalls) {
			t.Errorf("claude calls = %q, want %q", calls, wantCalls)
		}
	})

	t.Run("ログインしていない dir は、dir の名前でログインしていないことを返す", func(t *testing.T) {
		// Arrange
		var calls []string
		provider := fakeClaude("/tmp/empty", `{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty"}`, "", &calls)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := report.Account{Name: "/tmp/empty", Error: "not signed in; sign in with au account add claude <NAME>, or run claude with this config dir"}
		if account := service.Accounts[0]; account.Name != want.Name || account.Error != want.Error {
			t.Errorf("Fetch() account = %+v, want %+v", account, want)
		}
	})

	t.Run("取れた account を、dir の順の番号を付けて done に渡す", func(t *testing.T) {
		// Arrange
		provider := Provider{dirs: []string{"/tmp/a", "/tmp/b"}, run: func(context.Context, string, ...string) ([]byte, error) {
			return []byte(`{"loggedIn":false}`), nil
		}}
		var mu sync.Mutex
		got := map[int]string{}

		// Act
		provider.Fetch(context.Background(), func(i int, a report.Account) {
			mu.Lock()
			defer mu.Unlock()
			got[i] = a.Name
		})

		// Assert
		if want := map[int]string{0: "/tmp/a", 1: "/tmp/b"}; !maps.Equal(got, want) {
			t.Errorf("done got %v, want %v", got, want)
		}
	})

	t.Run("/usage の出力に usage_report が無ければ、読めない理由を返し、team の plan は planTier で書き換えない", func(t *testing.T) {
		// Arrange
		// subscription の枠を読めない Claude Code は、/usage に費用の要約だけを返す
		var calls []string
		usage := `{"type":"result","subtype":"success","is_error":false,"result":"Estimated cost:        $0.0000","local_command":"usage"}`
		provider := fakeClaude("/tmp/team", `{"loggedIn":true,"email":"claude2@example.com","subscriptionType":"team","planTier":"other"}`, usage, &calls)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := report.Account{Name: "claude2@example.com", Plan: "team", Error: "claude /usage showed no plan usage; sign in again with au account add claude <NAME> or with this config dir, or update claude"}
		if account := service.Accounts[0]; account.Name != want.Name || account.Plan != want.Plan || account.Error != want.Error {
			t.Errorf("Fetch() account = %+v, want %+v", account, want)
		}
	})

	t.Run("system の dir では、CLAUDE_CONFIG_DIR を付けずに claude を動かす", func(t *testing.T) {
		// Arrange
		var calls []string
		provider := fakeClaude("/home/user/.claude", `{"loggedIn":false}`, "", &calls)
		provider.system = "/home/user/.claude"

		// Act
		provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		if want := []string{": auth status --json"}; !slices.Equal(calls, want) {
			t.Errorf("claude calls = %q, want %q", calls, want)
		}
	})
}

func TestNew(t *testing.T) {
	t.Run("ログインの跡がある system の dir と、指定された dir を重ねずに並べる", func(t *testing.T) {
		// Arrange
		home := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		system := filepath.Join(home, ".claude")
		if err := os.MkdirAll(system, 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(system, ".credentials.json"), `{}`)
		extra := filepath.Join(home, "extra")

		// Act
		provider := New(home, []string{extra, system + "/"})

		// Assert
		want := []string{system, extra}
		if !slices.Equal(provider.dirs, want) {
			t.Errorf("New() dirs = %v, want %v", provider.dirs, want)
		}
	})
}
