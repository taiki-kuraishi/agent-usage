package usage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

// docs（https://opencode.ai/docs/console/go#usage）の応答の例
const openCodeGoExample = `{
  "usage": {
    "rolling": { "status": "ok", "percent": 30, "resetsAt": "2026-11-21T15:00:00.000Z" },
    "weekly": { "status": "rate-limited", "percent": 100, "resetsAt": "2026-11-23T00:00:00.000Z" },
    "monthly": { "status": "ok", "percent": 50, "resetsAt": "2026-12-01T00:00:00.000Z" }
  }
}`

func openCodeGoServer(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server.URL
}

func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func utc(value string) *time.Time {
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		panic(err)
	}
	return &t
}

func TestOpenCodeGo(t *testing.T) {
	t.Run("key ごとに Bearer で usage API を呼び、3 つの枠を key の順に返す", func(t *testing.T) {
		// Arrange
		url := openCodeGoServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.Header.Get("Authorization") {
			case "Bearer key-work":
				respond(http.StatusOK, openCodeGoExample)(w, r)
			case "Bearer key-personal":
				respond(http.StatusUnauthorized, `{"type":"error","error":{"type":"AuthError","message":"Unauthorized"}}`)(w, r)
			default:
				respond(http.StatusBadRequest, "")(w, r)
			}
		})
		keys := []Key{{Name: "personal", Value: "key-personal"}, {Name: "work", Value: "key-work"}}

		// Act
		service := openCodeGo(context.Background(), url, keys)

		// Assert
		want := Service{Name: "opencode-go", Accounts: []Account{
			{Name: "personal", Error: "invalid or expired API key (HTTP 401)"},
			{Name: "work", Windows: []Window{
				{Name: "5h", UsedPercent: 30, ResetsAt: utc("2026-11-21T15:00:00Z")},
				{Name: "weekly", UsedPercent: 100, ResetsAt: utc("2026-11-23T00:00:00Z")},
				{Name: "monthly", UsedPercent: 50, ResetsAt: utc("2026-12-01T00:00:00Z")},
			}},
		}}
		if !reflect.DeepEqual(service, want) {
			t.Errorf("openCodeGo() =\n%+v\nwant\n%+v", service, want)
		}
	})

	t.Run("403 は Go の契約が無いと返す", func(t *testing.T) {
		// Arrange
		url := openCodeGoServer(t, respond(http.StatusForbidden, `{"type":"error","error":{"type":"EntitlementError","message":"OpenCode Go subscription required."}}`))

		// Act
		service := openCodeGo(context.Background(), url, []Key{{Name: "work", Value: "key"}})

		// Assert
		if got, want := service.Accounts[0].Error, "no OpenCode Go subscription for this key (HTTP 403)"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
	})

	t.Run("応答に枠が欠けていると、形が違うと返す", func(t *testing.T) {
		// Arrange
		url := openCodeGoServer(t, respond(http.StatusOK, `{"usage":{"rolling":{"status":"ok","percent":1,"resetsAt":"2026-11-21T15:00:00.000Z"}}}`))

		// Act
		service := openCodeGo(context.Background(), url, []Key{{Name: "work", Value: "key"}})

		// Assert
		want := Account{Name: "work", Error: "unexpected response from opencode.ai: no weekly usage"}
		if !reflect.DeepEqual(service.Accounts[0], want) {
			t.Errorf("account = %+v, want %+v", service.Accounts[0], want)
		}
	})

	t.Run("key が無いと、渡し方を返す", func(t *testing.T) {
		// Act
		service := openCodeGo(context.Background(), "http://127.0.0.1:0", nil)

		// Assert
		want := Service{Name: "opencode-go", Error: "no API key: set OPENCODE_GO_API_KEY_<NAME>"}
		if !reflect.DeepEqual(service, want) {
			t.Errorf("openCodeGo() = %+v, want %+v", service, want)
		}
	})
}

func TestKeysFromEnv(t *testing.T) {
	t.Run("前置きの付いた環境変数から、名前を小文字にして名前の順に返す", func(t *testing.T) {
		// Arrange
		environ := []string{"OPENCODE_GO_API_KEY_WORK=key-work", "HOME=/home/user", "OPENCODE_GO_API_KEY_=key-empty-name", "OPENCODE_GO_API_KEY_PERSONAL=key-personal"}

		// Act
		keys := KeysFromEnv(environ)

		// Assert
		want := []Key{{Name: "personal", Value: "key-personal"}, {Name: "work", Value: "key-work"}}
		if !reflect.DeepEqual(keys, want) {
			t.Errorf("KeysFromEnv() = %+v, want %+v", keys, want)
		}
	})
}
