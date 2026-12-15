package agy

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

// fakeAgy は --version に version を、login --status に status を、usage に usage を返し、dir と引数を calls に残す。
func fakeAgy(version, status, usage string, calls *[]string) Provider {
	return Provider{
		dirs: []string{""},
		run: func(_ context.Context, dir string, args ...string) ([]byte, error) {
			*calls = append(*calls, call(dir, args))
			switch args[0] {
			case "--version":
				return []byte(version + "\n"), nil
			case "login":
				return []byte(status), nil
			default:
				return []byte(usage), nil
			}
		},
	}
}

// call は dir と引数を、calls に残す 1 行の文にする。
func call(dir string, args []string) string {
	return strings.TrimSpace(dir + " " + strings.Join(args, " "))
}

// describe は枠を、時刻の型の違いに左右されない「名前 使用率 リセットの時刻」の文にする。
func describe(windows []report.Window) []string {
	var out []string
	for _, w := range windows {
		at := "-"
		if w.ResetsAt != nil {
			at = w.ResetsAt.UTC().Format(time.RFC3339)
		}
		out = append(out, fmt.Sprintf("%s %.0f %s", w.Name, w.UsedPercent, at))
	}
	return out
}

// fakeAgyScript は PATH の先頭に、受けた引数と HOME と 2 つの環境変数を log に 1 行ずつ書いてから、cases の case 文で動く偽の agy を置き、log を読む関数を返す。
func fakeAgyScript(t *testing.T, cases string) func() string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	script := "#!/bin/sh\n" +
		`echo "$*|$HOME|${AGY_CLI_FORCE_FILE_TOKEN_STORAGE-}|$AGY_CLI_DISABLE_AUTO_UPDATE" >>"` + log + "\"\n" +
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

// lines は log の行を名前の順に並べる。account ごとの agy は並行に動くので、呼ばれた順は決まらない。
func lines(log string) []string {
	out := strings.Split(strings.TrimSuffix(log, "\n"), "\n")
	sort.Strings(out)
	return out
}

func TestProviderFetch(t *testing.T) {
	t.Run("agy 1.5.28 の usage の出力から、群ごとの 5h と weekly の枠を返し、名前を login --status の email にする", func(t *testing.T) {
		// Arrange
		usage, err := os.ReadFile("testdata/usage.txt")
		if err != nil {
			t.Fatal(err)
		}
		var calls []string
		provider := fakeAgy("1.5.28", "Signed in as me@example.com (Google OAuth).\n", "update check skipped\n"+string(usage), &calls)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		// 使っていない Claude and GPT models の群は、reset_time が 1970-01-01 なので時刻なしになる
		want := []string{
			"Gemini Models weekly 77 2026-12-09T00:49:25Z",
			"Gemini Models 5h 8 2026-12-04T09:31:24Z",
			"Claude and GPT models weekly 0 -",
			"Claude and GPT models 5h 0 -",
		}
		account := service.Accounts[0]
		if got := describe(account.Windows); !slices.Equal(got, want) {
			t.Errorf("Fetch() windows = %v, want %v", got, want)
		}
		if got, want := account.Name, "me@example.com"; got != want {
			t.Errorf("Fetch() account name = %q, want %q", got, want)
		}
		wantCalls := []string{"--version", "login --status", "usage --json"}
		if !slices.Equal(calls, wantCalls) {
			t.Errorf("agy calls = %q, want %q", calls, wantCalls)
		}
	})

	t.Run("1.5.28 より古い agy では、--version だけを動かして理由を返す", func(t *testing.T) {
		// Arrange
		var calls []string
		provider := fakeAgy("1.5.21", "", "", &calls)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := report.Service{Name: "agy", Error: `agy 1.5.28 or newer is needed to read usage (found "1.5.21")`}
		if service.Name != want.Name || service.Error != want.Error || !slices.Equal(calls, []string{"--version"}) {
			t.Errorf("Fetch() = %+v with calls %q, want %+v with calls [--version]", service, calls, want)
		}
	})

	t.Run("agy のエラーの行を、そのまま理由にして返す", func(t *testing.T) {
		// Arrange
		var calls []string
		provider := fakeAgy("1.5.28", "Signed in as me@example.com (Google OAuth).\n", `{"status":"ERROR","error":"not signed in"}`, &calls)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		if want := "agy usage failed: not signed in"; service.Accounts[0].Error != want {
			t.Errorf("Fetch() error = %q, want %q", service.Accounts[0].Error, want)
		}
	})

	t.Run("登録した dir が未ログインなら、usage を動かさずに au account add agy を促す", func(t *testing.T) {
		// Arrange
		dir := "/home/me/.config/agent-usage/agy/work"
		var calls []string
		provider := Provider{
			dirs: []string{dir},
			run: func(_ context.Context, runDir string, args ...string) ([]byte, error) {
				calls = append(calls, call(runDir, args))
				switch args[0] {
				case "--version":
					return []byte("1.5.28\n"), nil
				case "login":
					return nil, exec.Command("sh", "-c", "exit 1").Run()
				default:
					return nil, nil
				}
			},
		}

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		if want := "not signed in; sign in again with au account add agy work"; service.Accounts[0].Error != want {
			t.Errorf("Fetch() error = %q, want %q", service.Accounts[0].Error, want)
		}
		if want := []string{"--version", dir + " login --status"}; !slices.Equal(calls, want) {
			t.Errorf("agy calls = %q, want %q", calls, want)
		}
	})

	t.Run("既定のログインと登録した dir にだけ、HOME と file の token の環境変数を付ける", func(t *testing.T) {
		// Arrange
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "")
		log := fakeAgyScript(t, `--version) echo 1.5.28 ;;
"login --status") if [ "$HOME" = "`+home+`" ]; then echo "Signed in as me@example.com (Google OAuth)."; else echo "Signed in as work@example.com (Google OAuth)."; fi ;;
"usage --json") echo '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"weekly","name":"weekly","remaining_fraction":0.5,"reset_time":"2026-12-09T00:49:25Z"}]}]}}}' ;;`)
		dir := filepath.Join(t.TempDir(), "work")
		provider := New([]string{dir})

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := []string{
			"--version|" + home + "||true",
			"login --status|" + home + "||true",
			"login --status|" + dir + "|true|true",
			"usage --json|" + home + "||true",
			"usage --json|" + dir + "|true|true",
		}
		if got := lines(log()); !slices.Equal(got, want) {
			t.Errorf("agy calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		wantNames := []string{"me@example.com", "work@example.com"}
		var names []string
		for _, a := range service.Accounts {
			names = append(names, a.Name)
		}
		if !slices.Equal(names, wantNames) {
			t.Errorf("Fetch() names = %q, want %q", names, wantNames)
		}
		if got := describe(service.Accounts[1].Windows); !slices.Equal(got, []string{"Gemini Models weekly 50 2026-12-09T00:49:25Z"}) {
			t.Errorf("Fetch() work windows = %v", got)
		}
	})

	t.Run("agy が usage で sign in を促して終わったら、その文を理由にして返す", func(t *testing.T) {
		// Arrange
		fakeAgyScript(t, `--version) echo 1.5.28 ;;
"login --status") echo "Signed in as me@example.com (Google OAuth)." ;;
"usage --json") echo 'Error: Please sign in to view account usage. Launch the CLI without arguments to sign in.' >&2; exit 1 ;;`)

		// Act
		service := New(nil).Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		if want := "agy usage failed: Please sign in to view account usage. Launch the CLI without arguments to sign in."; service.Accounts[0].Error != want {
			t.Errorf("Fetch() error = %q, want %q", service.Accounts[0].Error, want)
		}
	})

	t.Run("login --status が exit code 1 以外で終わったら、stderr の理由を返す", func(t *testing.T) {
		// Arrange
		fakeAgyScript(t, `--version) echo 1.5.28 ;;
"login --status") echo "Error: cannot read credentials" >&2; exit 2 ;;`)

		// Act
		service := New(nil).Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		if want := "agy login --status failed: cannot read credentials"; service.Accounts[0].Error != want {
			t.Errorf("Fetch() error = %q, want %q", service.Accounts[0].Error, want)
		}
	})
}

func TestCommand(t *testing.T) {
	t.Run("環境に AGY_CLI_FORCE_FILE_TOKEN_STORAGE と AGY_CLI_DISABLE_AUTO_UPDATE があっても Command の値は 1 つだけにし、AGY_ADC_AUTH は既定のログインにだけ渡す", func(t *testing.T) {
		// Arrange
		home := t.TempDir()
		dir := filepath.Join(t.TempDir(), "work")
		t.Setenv("HOME", home)
		t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "false")
		t.Setenv("AGY_CLI_DISABLE_AUTO_UPDATE", "false")
		t.Setenv("AGY_ADC_AUTH", "1")

		values := func(env []string, name string) []string {
			var got []string
			for _, kv := range env {
				if k, v, _ := strings.Cut(kv, "="); k == name {
					got = append(got, v)
				}
			}
			return got
		}

		// Act
		withDir := Command(context.Background(), dir).Env
		withoutDir := Command(context.Background(), "").Env

		// Assert
		for _, want := range []struct {
			name  string
			value []string
		}{
			{"HOME", []string{dir}},
			{"AGY_CLI_FORCE_FILE_TOKEN_STORAGE", []string{"true"}},
			{"AGY_CLI_DISABLE_AUTO_UPDATE", []string{"true"}},
			// ADC のログインが残ると、登録した dir の行に ADC のアカウントの usage が出る
			{"AGY_ADC_AUTH", nil},
		} {
			if got := values(withDir, want.name); !slices.Equal(got, want.value) {
				t.Errorf("Command(%q) %s = %q, want %q", dir, want.name, got, want.value)
			}
		}
		for _, want := range []struct {
			name, value string
		}{
			{"HOME", home},
			{"AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "false"},
			{"AGY_CLI_DISABLE_AUTO_UPDATE", "true"},
			{"AGY_ADC_AUTH", "1"},
		} {
			if got := values(withoutDir, want.name); !slices.Equal(got, []string{want.value}) {
				t.Errorf("Command(\"\") %s = %q, want [%q]", want.name, got, want.value)
			}
		}
	})
}

func TestLayout(t *testing.T) {
	t.Run("既定のログインを先頭に、登録した dir を重複を除いて並べる", func(t *testing.T) {
		// Arrange
		provider := New([]string{"/a", "/a/", "/b"})

		// Act
		accounts := provider.Layout().Accounts

		// Assert
		want := []string{"signed-in account", "/a", "/b"}
		if !slices.Equal(accounts, want) {
			t.Errorf("Layout() accounts = %q, want %q", accounts, want)
		}
	})
}

func TestSupported(t *testing.T) {
	t.Run("--version の出力の中の最初の x.y.z を、1.5.28 と比べる", func(t *testing.T) {
		// Arrange
		outputs := []string{"1.5.27", "agy 1.5.28\n", "Antigravity CLI 1.5.29 (build 7)", "2.0.0", "unknown"}

		// Act
		var got []bool
		for _, o := range outputs {
			got = append(got, supported(o))
		}

		// Assert
		want := []bool{false, true, true, true, false}
		if !slices.Equal(got, want) {
			t.Errorf("supported(%q) = %v, want %v", outputs, got, want)
		}
	})
}
