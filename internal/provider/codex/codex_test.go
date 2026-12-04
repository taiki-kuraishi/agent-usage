package codex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

// signedInDir は ChatGPT でログインした auth.json を置いた home を作る。
func signedInDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	idToken := "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"email":"codex1@example.com"}`)) + ".sig"
	auth := `{"tokens":{"access_token":"token-1","account_id":"account-1","id_token":"` + idToken + `"}}`
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(auth), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func server(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	return s.URL
}

func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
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
	t.Run("usage API の応答から、id_token の email・plan・長さで分けた枠を返す", func(t *testing.T) {
		// Arrange
		body, err := os.ReadFile("testdata/usage.json")
		if err != nil {
			t.Fatal(err)
		}
		var gotHeader http.Header
		url := server(t, func(w http.ResponseWriter, r *http.Request) {
			gotHeader = r.Header
			_, _ = w.Write(body)
		})

		// Act
		service := Provider{dirs: []string{signedInDir(t)}, url: url}.Fetch(context.Background())

		// Assert
		account := service.Accounts[0]
		if account.Name != "codex1@example.com" || account.Plan != "pro" || account.Error != "" {
			t.Errorf("Fetch() account = %+v, want codex1@example.com · pro", account)
		}
		// 応答の primary_window は 604800 秒なので、5h ではなく weekly になる
		want := []string{"weekly 3 2026-12-10T08:27:11Z"}
		if got := describe(account.Windows); !slices.Equal(got, want) {
			t.Errorf("Fetch() windows = %v, want %v", got, want)
		}
		if gotHeader.Get("Authorization") != "Bearer token-1" || gotHeader.Get("ChatGPT-Account-Id") != "account-1" {
			t.Errorf("request headers = %v, want the bearer token and the account id", gotHeader)
		}
	})

	t.Run("5h と weekly の枠が無ければ、席ごとの月の上限を monthly にする", func(t *testing.T) {
		// Arrange
		url := server(t, respond(http.StatusOK, `{"plan_type":"business","rate_limit":null,"spend_control":{"individual_limit":{"remaining_percent":40,"reset_at":1798761600}}}`))

		// Act
		service := Provider{dirs: []string{signedInDir(t)}, url: url}.Fetch(context.Background())

		// Assert
		want := []string{"monthly 60 2027-01-01T00:00:00Z"}
		if got := describe(service.Accounts[0].Windows); !slices.Equal(got, want) {
			t.Errorf("Fetch() windows = %v, want %v", got, want)
		}
	})

	t.Run("401 なら token の期限切れとして返す", func(t *testing.T) {
		// Arrange
		url := server(t, respond(http.StatusUnauthorized, `{}`))

		// Act
		service := Provider{dirs: []string{signedInDir(t)}, url: url}.Fetch(context.Background())

		// Assert
		want := "ChatGPT token expired or revoked (HTTP 401); run codex with this home to sign in again"
		if got := service.Accounts[0].Error; got != want {
			t.Errorf("Fetch() error = %q, want %q", got, want)
		}
	})

	t.Run("API key でログインした home は、usage が無いとして dir の名前で返す", func(t *testing.T) {
		// Arrange
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"OPENAI_API_KEY":"key-1","tokens":null}`), 0o600); err != nil {
			t.Fatal(err)
		}

		// Act
		service := Provider{dirs: []string{dir}, url: "http://127.0.0.1:0"}.Fetch(context.Background())

		// Assert
		want := report.Account{Name: dir, Error: "no ChatGPT sign-in in auth.json; API key sign-ins have no usage limits"}
		if account := service.Accounts[0]; account.Name != want.Name || account.Error != want.Error {
			t.Errorf("Fetch() account = %+v, want %+v", account, want)
		}
	})
}

func TestWindows(t *testing.T) {
	t.Run("長さが 5h と weekly に合わない枠は、primary を 5h、secondary を weekly とみなす", func(t *testing.T) {
		// Arrange
		var body usageResponse
		if err := json.Unmarshal([]byte(`{"rate_limit":{"primary_window":{"used_percent":10,"limit_window_seconds":3600},"secondary_window":{"used_percent":20,"limit_window_seconds":86400}}}`), &body); err != nil {
			t.Fatal(err)
		}

		// Act
		got := describe(windows(body))

		// Assert
		want := []string{"5h 10 -", "weekly 20 -"}
		if !slices.Equal(got, want) {
			t.Errorf("windows() = %v, want %v", got, want)
		}
	})
}
