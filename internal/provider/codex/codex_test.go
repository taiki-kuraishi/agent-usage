package codex

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

// fakeAppServer は送られた要求を sent に残し、out を app-server の stdout として返す。
func fakeAppServer(out string, sent *[]byte) Provider {
	return Provider{
		dirs: []string{"/home/user/.codex"},
		run: func(_ context.Context, _ string, requests []byte) ([]byte, error) {
			*sent = requests
			return []byte(out), nil
		},
	}
}

// answers は account/read と account/rateLimits/read への応答を、app-server の stdout の形にする。
func answers(account, rateLimits string) string {
	return `{"id":1,"result":{}}` + "\n" + `{"id":2,"result":` + account + "}\n" + `{"id":3,` + rateLimits + "}\n"
}

const chatgpt = `{"account":{"type":"chatgpt","email":"codex1@example.com","planType":"business"}}`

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
	t.Run("codex 0.173.0 の app-server の応答から、email・plan・長さで分けた枠を返し、agent-usage と名乗る", func(t *testing.T) {
		// Arrange
		out, err := os.ReadFile("testdata/app-server.jsonl")
		if err != nil {
			t.Fatal(err)
		}
		var sent []byte
		provider := fakeAppServer(string(out), &sent)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		account := service.Accounts[0]
		if account.Name != "codex1@example.com" || account.Plan != "pro" || account.Error != "" {
			t.Errorf("Fetch() account = %+v, want codex1@example.com · pro", account)
		}
		// 応答の primary は 10080 分なので、5h ではなく weekly になる
		want := []string{"weekly 3 2026-12-10T08:27:11Z"}
		if got := describe(account.Windows); !slices.Equal(got, want) {
			t.Errorf("Fetch() windows = %v, want %v", got, want)
		}
		if !bytes.Contains(sent, []byte(`"clientInfo":{"name":"agent-usage","version":`)) {
			t.Errorf("requests = %s, want initialize with the agent-usage client name", sent)
		}
	})

	t.Run("5h と weekly の枠が無ければ、席ごとの月の上限を monthly にする", func(t *testing.T) {
		// Arrange
		var sent []byte
		provider := fakeAppServer(answers(chatgpt, `"result":{"rateLimits":{"primary":null,"secondary":null,"individualLimit":{"limit":"100","used":"60","remainingPercent":40,"resetsAt":1798761600}}}`), &sent)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := []string{"monthly 60 2027-01-01T00:00:00Z"}
		if got := describe(service.Accounts[0].Windows); !slices.Equal(got, want) {
			t.Errorf("Fetch() windows = %v, want %v", got, want)
		}
	})

	t.Run("rate limit の取得が 401 で失敗したら、ログインの期限切れとして返す", func(t *testing.T) {
		// Arrange
		// codex 0.173.0 の app-server が、取り消された token で返した文
		message := `failed to fetch codex rate limits: GET https://chatgpt.com/backend-api/wham/usage failed: 401 Unauthorized; content-type=text/plain; body={\n  \"error\": {\n    \"code\": \"invalid_issuer\"\n  }\n}`
		var sent []byte
		provider := fakeAppServer(answers(chatgpt, `"error":{"code":-32603,"message":"`+message+`"}`), &sent)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := report.Account{Name: "codex1@example.com", Error: "ChatGPT sign-in expired or revoked; sign in again with au account add codex <NAME>, or run codex login with this home"}
		if account := service.Accounts[0]; account.Name != want.Name || account.Error != want.Error {
			t.Errorf("Fetch() account = %+v, want %+v", account, want)
		}
	})

	t.Run("API key でログインした home は、usage が無いとして dir の名前で返す", func(t *testing.T) {
		// Arrange
		var sent []byte
		provider := fakeAppServer(answers(`{"account":{"type":"apiKey"},"requiresOpenaiAuth":true}`, `"error":{"code":-32600,"message":"chatgpt authentication required to read rate limits"}`), &sent)

		// Act
		service := provider.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := report.Account{Name: "/home/user/.codex", Error: "signed in with apiKey, not ChatGPT; only ChatGPT sign-ins have usage limits"}
		if account := service.Accounts[0]; account.Name != want.Name || account.Error != want.Error {
			t.Errorf("Fetch() account = %+v, want %+v", account, want)
		}
	})
}

func TestWindows(t *testing.T) {
	t.Run("長さの分からない枠は、空いている側（primary は 5h、secondary は weekly）に入れる", func(t *testing.T) {
		// Arrange
		ten, twenty := 10.0, 20.0
		limits := rateLimits{Primary: &usageWindow{UsedPercent: &ten, WindowDurationMins: 300}, Secondary: &usageWindow{UsedPercent: &twenty}}

		// Act
		got := describe(windows(limits))

		// Assert
		want := []string{"5h 10 -", "weekly 20 -"}
		if !slices.Equal(got, want) {
			t.Errorf("windows() = %v, want %v", got, want)
		}
	})
}

func TestRunAppServer(t *testing.T) {
	t.Run("応答がそろったら stdin を閉じ、stdin が閉じるまで終わらない app-server を待たずに応答を返す", func(t *testing.T) {
		// Arrange
		// 偽の codex は要求を 4 行読んでから、実物と同じく id 3 を id 2 より先に返し、stdin が閉じるまで待つ
		bin := t.TempDir()
		script := "#!/bin/sh\nfor i in 1 2 3 4; do read -r line; done\n" +
			`echo '{"id":1,"result":{}}'` + "\n" +
			`echo '{"id":3,"result":{"rateLimits":{}}}'` + "\n" +
			`echo '{"method":"account/updated","params":{}}'` + "\n" +
			`echo '{"id":2,"result":{"account":null}}'` + "\n" +
			"cat >/dev/null\n"
		if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// Act
		out, err := runAppServer(ctx, t.TempDir(), requests)

		// Assert
		if err != nil || !bytes.Contains(out, []byte(`{"id":2,`)) || !bytes.Contains(out, []byte(`{"id":3,`)) {
			t.Errorf("runAppServer() = %q, %v; want the answers to id 2 and 3 without an error", out, err)
		}
	})
}
