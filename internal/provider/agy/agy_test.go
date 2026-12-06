package agy

import (
	"context"
	"fmt"
	"os"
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
		wantCalls := []string{"--version", "-p /usage --output-format json --print-timeout 20s"}
		if !slices.Equal(calls, wantCalls) {
			t.Errorf("agy calls = %q, want %q", calls, wantCalls)
		}
	})

	t.Run("1.1.11 より古い agy では、--version だけを動かして理由を返す", func(t *testing.T) {
		// Arrange
		var calls []string
		provider := fakeAgy("1.1.10", "", &calls)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := report.Service{Name: "agy", Error: `agy 1.1.11 or newer is needed to read usage without spending quota (found "1.1.10")`}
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
		if want := "agy /usage failed: not signed in"; service.Error != want {
			t.Errorf("Fetch() error = %q, want %q", service.Error, want)
		}
	})
}

func TestSupported(t *testing.T) {
	t.Run("--version の出力の中の最初の x.y.z を、1.1.11 と比べる", func(t *testing.T) {
		// Arrange
		outputs := []string{"1.1.10", "agy 1.1.11\n", "Antigravity CLI 1.5.23 (build 7)", "2.0.0", "unknown"}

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
