package opencodego

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

// docs（https://opencode.ai/docs/console/go#usage）に載っている path。opencode-go-usage の zen/go/v1/usage は docs に無い
const usageURL = "https://opencode.ai/inference/go/v1/usage"

var client = &http.Client{Timeout: 10 * time.Second}

// Key は名前を付けた OpenCode Go の API key。
type Key struct {
	Name  string
	Value string
}

// Keys は登録した key を、名前の順に返す。
func Keys(saved map[string]string) []Key {
	keys := make([]Key, 0, len(saved))
	for _, name := range slices.Sorted(maps.Keys(saved)) {
		keys = append(keys, Key{Name: name, Value: saved[name]})
	}
	return keys
}

// Provider は OpenCode Go の key ごとに usage API を呼ぶ。
type Provider struct {
	keys []Key
	url  string
}

// New は keys の usage を公式の usage API で取る Provider を返す。
func New(keys []Key) Provider {
	return Provider{keys: keys, url: usageURL}
}

// Layout は key ごとの account を、key の名前で並べる。
func (p Provider) Layout() usage.Layout {
	names := make([]string, len(p.keys))
	for i, k := range p.keys {
		names[i] = k.Name
	}
	return usage.Layout{Service: "opencode-go", Accounts: names}
}

// Fetch は key ごとに usage API を並行に呼び、取れた account から done に渡して、opencode-go の Service を返す。
func (p Provider) Fetch(ctx context.Context, done func(int, report.Account)) report.Service {
	keys, url := p.keys, p.url
	if len(keys) == 0 {
		return report.Service{Name: "opencode-go", Error: "no API key: run au account add opencode-go <NAME>"}
	}
	accounts := make([]report.Account, len(keys))
	var wg sync.WaitGroup
	for i, key := range keys {
		wg.Go(func() { accounts[i] = account(ctx, url, key); done(i, accounts[i]) })
	}
	wg.Wait()
	return report.Service{Name: "opencode-go", Accounts: accounts}
}

type usageWindow struct {
	Percent  *float64   `json:"percent"`
	ResetsAt *time.Time `json:"resetsAt"`
}

// account は 1 つの key で usage API を呼び、3 つの枠か、表示する失敗の文を返す。
// key は Authorization header にだけ載せ、失敗の文には入れない。
// 1. opencode.ai に届かなければ、通信の失敗として返す
// 2. 401 は key が無効として返す
// 3. 403 は Go の契約が無いとして返す
// 4. それ以外の失敗の応答は HTTP の status を返す
// 5. 成功の応答は 3 つの枠を読み取る
func account(ctx context.Context, url string, key Key) report.Account {
	account := report.Account{Name: key.Name}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		account.Error = err.Error()
		return account
	}
	req.Header.Set("Authorization", "Bearer "+key.Value)
	res, err := client.Do(req)

	// Step 1: opencode.ai に届かなければ、通信の失敗として返す
	if err != nil {
		account.Error = fmt.Sprintf("could not reach opencode.ai: %v", err)
		return account
	}
	defer res.Body.Close()

	switch {
	// Step 2: 401 は key が無効として返す
	case res.StatusCode == http.StatusUnauthorized:
		account.Error = "invalid or expired API key (HTTP 401)"
		return account
	// Step 3: 403 は Go の契約が無いとして返す
	case res.StatusCode == http.StatusForbidden:
		account.Error = "no OpenCode Go subscription for this key (HTTP 403)"
		return account
	// Step 4: それ以外の失敗の応答は HTTP の status を返す
	case res.StatusCode != http.StatusOK:
		account.Error = fmt.Sprintf("opencode.ai answered HTTP %d", res.StatusCode)
		return account
	}

	// Step 5: 成功の応答は 3 つの枠を読み取る
	var body struct {
		Usage struct {
			Rolling *usageWindow `json:"rolling"`
			Weekly  *usageWindow `json:"weekly"`
			Monthly *usageWindow `json:"monthly"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		account.Error = fmt.Sprintf("unexpected response from opencode.ai: %v", err)
		return account
	}
	for _, w := range []struct {
		name string
		w    *usageWindow
	}{{"5h", body.Usage.Rolling}, {"weekly", body.Usage.Weekly}, {"monthly", body.Usage.Monthly}} {
		if w.w == nil || w.w.Percent == nil || w.w.ResetsAt == nil {
			account.Windows = nil
			account.Error = "unexpected response from opencode.ai: no " + w.name + " usage"
			return account
		}
		account.Windows = append(account.Windows, report.Window{Name: w.name, UsedPercent: *w.w.Percent, ResetsAt: w.w.ResetsAt})
	}
	return account
}
