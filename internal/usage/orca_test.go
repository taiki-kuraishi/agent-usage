package usage

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"
)

func readOrcaRecording(t *testing.T) map[string]any {
	t.Helper()
	data, err := os.ReadFile("testdata/orca-account-list.json")
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func marshal(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func window(name string, percent float64, resetsAtMilli int64) Window {
	resetsAt := time.UnixMilli(resetsAtMilli)
	return Window{Name: name, UsedPercent: percent, ResetsAt: &resetsAt}
}

func TestParseOrca(t *testing.T) {
	t.Run("記録した出力から claude・codex・agy のアカウントごとの枠を読む", func(t *testing.T) {
		// Arrange
		data := marshal(t, readOrcaRecording(t))

		// Act
		services := parseOrca(data)

		// Assert
		want := []Service{
			{Name: "claude", Accounts: []Account{
				{Name: "claude2@example.com", Current: true, Plan: "team", Windows: []Window{
					window("5h", 43, 1796364000444), window("weekly", 23, 1796846400444), window("fable weekly", 0, 1796846400000),
				}},
				{Name: "system", Error: "Claude usage updates the next time Claude runs."},
				{Name: "claude1@example.com", Plan: "max_5x", Windows: []Window{
					window("5h", 30, 1796356799934), window("weekly", 86, 1796446799934), window("fable weekly", 0, 1796446800000),
				}},
			}},
			{Name: "codex", Accounts: []Account{
				{Name: "codex1@example.com", Current: true, Plan: "pro", Windows: []Window{window("weekly", 1, 1796891231000)}},
				{Name: "system", Error: "Codex not signed in"},
			}},
			{Name: "agy", Accounts: []Account{
				{Name: "current login", Windows: []Window{
					window("Gemini Models · Weekly", 75, 1796777365000),
					window("Gemini Models · Five Hour", 100, 1796358684000),
					{Name: "Claude and GPT models · Weekly"},
					{Name: "Claude and GPT models · Five Hour"},
				}},
			}},
		}
		if !reflect.DeepEqual(services, want) {
			t.Errorf("parseOrca() =\n%+v\nwant\n%+v", services, want)
		}
	})

	t.Run("result.rateLimits が無いと、3 つとも形が変わったと返す", func(t *testing.T) {
		// Arrange
		out := readOrcaRecording(t)
		delete(out["result"].(map[string]any), "rateLimits")
		data := marshal(t, out)

		// Act
		services := parseOrca(data)

		// Assert
		reason := "orca account list --json has no result.rateLimits (format may have changed)"
		want := []Service{{Name: "claude", Error: reason}, {Name: "codex", Error: reason}, {Name: "agy", Error: reason}}
		if !reflect.DeepEqual(services, want) {
			t.Errorf("parseOrca() = %+v, want %+v", services, want)
		}
	})

	t.Run("1 つのサービスの rateLimits が無いと、そのサービスだけ理由を返す", func(t *testing.T) {
		// Arrange
		out := readOrcaRecording(t)
		delete(out["result"].(map[string]any)["rateLimits"].(map[string]any), "codex")
		data := marshal(t, out)

		// Act
		services := parseOrca(data)

		// Assert
		got := []string{services[0].Error, services[1].Error, services[2].Error}
		want := []string{"", "orca account list --json has no result.rateLimits.codex (format may have changed)", ""}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("errors = %q, want %q", got, want)
		}
	})

	t.Run("orca が取得中のアカウントは、形の変化ではなく取得中と返す", func(t *testing.T) {
		// Arrange
		out := readOrcaRecording(t)
		inactive := out["result"].(map[string]any)["rateLimits"].(map[string]any)["inactiveClaudeAccounts"].([]any)
		inactive[1] = map[string]any{"accountId": "00000000-0000-0000-0000-000000000002", "rateLimits": nil, "updatedAt": 0, "isFetching": true}
		data := marshal(t, out)

		// Act
		services := parseOrca(data)

		// Assert
		want := Account{Name: "claude1@example.com", Error: "orca is still fetching the usage of this account"}
		if !reflect.DeepEqual(services[0].Accounts[2], want) {
			t.Errorf("account = %+v, want %+v", services[0].Accounts[2], want)
		}
	})

	t.Run("orca が失敗を返すと、3 つともその文を返す", func(t *testing.T) {
		// Arrange
		data := []byte(`{"ok":false,"error":{"code":"runtime_error","message":"Orca is not running"}}`)

		// Act
		services := parseOrca(data)

		// Assert
		reason := "orca account list failed: Orca is not running"
		want := []Service{{Name: "claude", Error: reason}, {Name: "codex", Error: reason}, {Name: "agy", Error: reason}}
		if !reflect.DeepEqual(services, want) {
			t.Errorf("parseOrca() = %+v, want %+v", services, want)
		}
	})
}
