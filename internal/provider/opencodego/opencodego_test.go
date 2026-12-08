package opencodego

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

// docs（https://opencode.ai/docs/console/go#usage）の応答の例
const example = `{
  "usage": {
    "rolling": { "status": "ok", "percent": 30, "resetsAt": "2026-11-21T15:00:00.000Z" },
    "weekly": { "status": "rate-limited", "percent": 100, "resetsAt": "2026-11-23T00:00:00.000Z" },
    "monthly": { "status": "ok", "percent": 50, "resetsAt": "2026-12-01T00:00:00.000Z" }
  }
}`

func server(t *testing.T, handler http.HandlerFunc) string {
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

func TestProviderFetch(t *testing.T) {
	t.Run("key ごとに Bearer で usage API を呼び、3 つの枠を key の順に返す", func(t *testing.T) {
		// Arrange
		url := server(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.Header.Get("Authorization") {
			case "Bearer key-work":
				respond(http.StatusOK, example)(w, r)
			case "Bearer key-personal":
				respond(http.StatusUnauthorized, `{"type":"error","error":{"type":"AuthError","message":"Unauthorized"}}`)(w, r)
			default:
				respond(http.StatusBadRequest, "")(w, r)
			}
		})
		keys := []Key{{Name: "personal", Value: "key-personal"}, {Name: "work", Value: "key-work"}}

		// Act
		service := Provider{keys: keys, url: url}.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := report.Service{Name: "opencode-go", Accounts: []report.Account{
			{Name: "personal", Error: "invalid or expired API key (HTTP 401)"},
			{Name: "work", Windows: []report.Window{
				{Name: "5h", UsedPercent: 30, ResetsAt: utc("2026-11-21T15:00:00Z")},
				{Name: "weekly", UsedPercent: 100, ResetsAt: utc("2026-11-23T00:00:00Z")},
				{Name: "monthly", UsedPercent: 50, ResetsAt: utc("2026-12-01T00:00:00Z")},
			}},
		}}
		if !reflect.DeepEqual(service, want) {
			t.Errorf("Fetch() =\n%+v\nwant\n%+v", service, want)
		}
	})

	t.Run("取れた account を、key の順の番号を付けて done に渡す", func(t *testing.T) {
		// Arrange
		url := server(t, respond(http.StatusUnauthorized, ""))
		keys := []Key{{Name: "personal", Value: "key-personal"}, {Name: "work", Value: "key-work"}}
		var mu sync.Mutex
		got := map[int]string{}

		// Act
		Provider{keys: keys, url: url}.Fetch(context.Background(), func(i int, a report.Account) {
			mu.Lock()
			defer mu.Unlock()
			got[i] = a.Name
		})

		// Assert
		want := map[int]string{0: "personal", 1: "work"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("done got %v, want %v", got, want)
		}
	})

	t.Run("403 は Go の契約が無いと返す", func(t *testing.T) {
		// Arrange
		url := server(t, respond(http.StatusForbidden, `{"type":"error","error":{"type":"EntitlementError","message":"OpenCode Go subscription required."}}`))

		// Act
		service := Provider{keys: []Key{{Name: "work", Value: "key"}}, url: url}.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		if got, want := service.Accounts[0].Error, "no OpenCode Go subscription for this key (HTTP 403)"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
	})

	t.Run("応答に枠が欠けていると、形が違うと返す", func(t *testing.T) {
		// Arrange
		url := server(t, respond(http.StatusOK, `{"usage":{"rolling":{"status":"ok","percent":1,"resetsAt":"2026-11-21T15:00:00.000Z"}}}`))

		// Act
		service := Provider{keys: []Key{{Name: "work", Value: "key"}}, url: url}.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := report.Account{Name: "work", Error: "unexpected response from opencode.ai: no weekly usage"}
		if !reflect.DeepEqual(service.Accounts[0], want) {
			t.Errorf("account = %+v, want %+v", service.Accounts[0], want)
		}
	})

	t.Run("key が無いと、渡し方を返す", func(t *testing.T) {
		// Act
		service := Provider{keys: nil, url: "http://127.0.0.1:0"}.Fetch(context.Background(), func(int, report.Account) {})

		// Assert
		want := report.Service{Name: "opencode-go", Error: "no API key: run au account add opencode-go <NAME>"}
		if !reflect.DeepEqual(service, want) {
			t.Errorf("Fetch() = %+v, want %+v", service, want)
		}
	})
}

func TestKeys(t *testing.T) {
	t.Run("登録した key を名前の順に並べる", func(t *testing.T) {
		// Arrange
		saved := map[string]string{"work": "key-work", "personal": "key-personal"}

		// Act
		keys := Keys(saved)

		// Assert
		want := []Key{{Name: "personal", Value: "key-personal"}, {Name: "work", Value: "key-work"}}
		if !reflect.DeepEqual(keys, want) {
			t.Errorf("Keys() = %+v, want %+v", keys, want)
		}
	})
}
