package agy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

// fakeAgy は --version に version を、/usage に usage を返し、呼ばれた引数を calls に残す。
func fakeAgy(version, usage string, calls *[]string) Provider {
	return Provider{
		billed: &atomic.Bool{},
		run: func(_ context.Context, args ...string) ([]byte, error) {
			*calls = append(*calls, strings.Join(args, " "))
			if args[0] == "--version" {
				return []byte(version + "\n"), nil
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
		out = append(out, fmt.Sprintf("%s %.0f %s", w.Name, w.UsedPercent, at))
	}
	return out
}

func TestProviderFetch(t *testing.T) {
	t.Run("agy 1.5.23 の /usage の出力から、群ごとの 5h と weekly の枠を返す", func(t *testing.T) {
		// Arrange
		usage, err := os.ReadFile("testdata/usage.txt")
		if err != nil {
			t.Fatal(err)
		}
		var calls []string
		provider := fakeAgy("1.5.23", "update check skipped\n"+string(usage), &calls)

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
		if got := describe(service.Accounts[0].Windows); !slices.Equal(got, want) {
			t.Errorf("Fetch() windows = %v, want %v", got, want)
		}
		wantCalls := []string{"--version", "usage --json"}
		if !slices.Equal(calls, wantCalls) {
			t.Errorf("agy calls = %q, want %q", calls, wantCalls)
		}
	})

	t.Run("1.5.22 より古い agy では、--version だけを動かして理由を返す", func(t *testing.T) {
		// Arrange
		var calls []string
		provider := fakeAgy("1.5.21", "", &calls)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := report.Service{Name: "agy", Error: `agy 1.5.22 or newer is needed to read usage (found "1.5.21")`}
		if service.Name != want.Name || service.Error != want.Error || !slices.Equal(calls, []string{"--version"}) {
			t.Errorf("Fetch() = %+v with calls %q, want %+v with calls [--version]", service, calls, want)
		}
	})

	t.Run("/usage が model の turn を使ったら、次の Fetch では agy を動かさない", func(t *testing.T) {
		// Arrange
		var calls []string
		provider := fakeAgy("1.5.23", `{"status":"SUCCESS","conversation_id":"c-1","num_turns":1,"response":"..."}`, &calls)
		provider.Fetch(context.Background(), func(int, report.Account) {})

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := "stopped: agy ran /usage as a billed model turn; check the agy version"
		if service.Error != want {
			t.Errorf("Fetch() error = %q, want %q", service.Error, want)
		}
	})

	t.Run("agy のエラーの行を、そのまま理由にして返す", func(t *testing.T) {
		// Arrange
		var calls []string
		provider := fakeAgy("1.5.23", `{"status":"ERROR","error":"not signed in"}`, &calls)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		if want := "agy usage failed: not signed in"; service.Error != want {
			t.Errorf("Fetch() error = %q, want %q", service.Error, want)
		}
	})

	t.Run("login が無く agy が sign in を促して終わったら、その文を理由として読む", func(t *testing.T) {
		// Arrange
		// 偽の agy は、login が無いときの agy 1.5.25 の usage と同じく、stdout を空にして stderr に Error: の行を書いて終わる
		bin := t.TempDir()
		script := "#!/bin/sh\n" +
			`echo 'Error: Please sign in to view account usage. Launch the CLI without arguments to sign in.' >&2` + "\n" +
			"exit 1\n"
		if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		_, err := runAgy(context.Background(), usageArgs...)

		// Act
		got := reason(err)

		// Assert
		if want := "Please sign in to view account usage. Launch the CLI without arguments to sign in."; got != want {
			t.Errorf("reason() = %q, want %q", got, want)
		}
	})
}

func TestSupported(t *testing.T) {
	t.Run("--version の出力の中の最初の x.y.z を、1.5.22 と比べる", func(t *testing.T) {
		// Arrange
		outputs := []string{"1.5.21", "agy 1.5.22\n", "Antigravity CLI 1.5.23 (build 7)", "2.0.0", "unknown"}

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
