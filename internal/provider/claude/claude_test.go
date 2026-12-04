package claude

import (
	"context"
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

// signedInDir は .credentials.json と .claude.json を置いた設定の dir を作る。
func signedInDir(t *testing.T, subscription, tier string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".credentials.json"), `{"claudeAiOauth":{"accessToken":"token-1","subscriptionType":"`+subscription+`","rateLimitTier":"`+tier+`"}}`)
	write(t, filepath.Join(dir, ".claude.json"), `{"oauthAccount":{"emailAddress":"claude1@example.com"}}`)
	return dir
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func server(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	return s.URL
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
	t.Run("usage API の応答から、email・max の倍率の plan・5h・weekly・fable weekly の枠を返す", func(t *testing.T) {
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
		dir := signedInDir(t, "max", "default_claude_max_5x")

		// Act
		service := Provider{dirs: []string{dir}, url: url}.Fetch(context.Background())

		// Assert
		account := service.Accounts[0]
		if account.Name != "claude1@example.com" || account.Plan != "max_5x" || account.Error != "" {
			t.Errorf("Fetch() account = %+v, want claude1@example.com · max_5x", account)
		}
		want := []string{"5h 65 2026-12-04T06:00:00Z", "weekly 26 2026-12-09T20:00:00Z", "fable weekly 0 2026-12-09T20:00:00Z"}
		if got := describe(account.Windows); !slices.Equal(got, want) {
			t.Errorf("Fetch() windows = %v, want %v", got, want)
		}
		if gotHeader.Get("Authorization") != "Bearer token-1" || gotHeader.Get("anthropic-beta") != "oauth-2025-04-20" {
			t.Errorf("request headers = %v, want the bearer token and the oauth beta", gotHeader)
		}
	})

	t.Run("401 なら token の期限切れとして返し、team の plan は tier で書き換えない", func(t *testing.T) {
		// Arrange
		url := server(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"OAuth access token has expired."}}`))
		})
		dir := signedInDir(t, "team", "default_claude_max_5x")

		// Act
		service := Provider{dirs: []string{dir}, url: url}.Fetch(context.Background())

		// Assert
		want := report.Account{Name: "claude1@example.com", Plan: "team", Error: "OAuth token expired or revoked; run claude with this config dir to sign in again"}
		if account := service.Accounts[0]; account.Name != want.Name || account.Plan != want.Plan || account.Error != want.Error {
			t.Errorf("Fetch() account = %+v, want %+v", account, want)
		}
	})

	t.Run("token の無い dir は、ログインしていないとして dir の名前で返す", func(t *testing.T) {
		// Arrange
		dir := t.TempDir()

		// Act
		service := Provider{dirs: []string{dir}, url: "http://127.0.0.1:0"}.Fetch(context.Background())

		// Assert
		want := report.Account{Name: dir, Error: "not signed in: no OAuth token found"}
		if account := service.Accounts[0]; account.Name != want.Name || account.Error != want.Error {
			t.Errorf("Fetch() account = %+v, want %+v", account, want)
		}
	})
}

func TestNew(t *testing.T) {
	t.Run("system の dir と Orca の claude-profiles のうちログインの跡がある dir と、指定された dir を並べる", func(t *testing.T) {
		// Arrange
		home := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		system := filepath.Join(home, ".claude")
		profile := filepath.Join(home, "orca", "claude-profiles", "a", "home")
		for _, d := range []string{system, profile} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		write(t, filepath.Join(system, ".credentials.json"), `{}`)
		write(t, filepath.Join(profile, ".credentials.json"), `{}`)
		extra := filepath.Join(home, "extra")

		// Act
		provider := New(home, []string{filepath.Join(home, "orca")}, []string{extra, system + "/"})

		// Assert
		want := []string{system, profile, extra}
		if !slices.Equal(provider.dirs, want) {
			t.Errorf("New() dirs = %v, want %v", provider.dirs, want)
		}
	})
}
