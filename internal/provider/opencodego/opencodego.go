package opencodego

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

// docs（https://opencode.ai/docs/console/go#usage）に載っている path。opencode-go-usage の zen/go/v1/usage は docs に無い
const usageURL = "https://opencode.ai/inference/go/v1/usage"

// KeyEnvPrefix は OpenCode Go の key を渡す環境変数の名前の前置き。後ろの部分が key の名前になる。
const KeyEnvPrefix = "OPENCODE_GO_API_KEY_"

var client = &http.Client{Timeout: 10 * time.Second}

// Key は名前を付けた OpenCode Go の API key。
type Key struct {
	Name  string
	Value string
}

// Keys は登録した key と、KEY=VALUE の並びのうち前置きの付いた環境変数の key を、名前の順に返す。
// 同じ名前は環境変数の key を使い、file を書き換えずに一度だけ別の key で試せるようにする
// 1. 登録した key を、名前から引ける形に写す
// 2. 前置きが付き、名前と値が空でない環境変数だけを、名前を小文字にして上書きする
// 3. 名前の順に並べる
func Keys(saved map[string]string, environ []string) []Key {
	// Step 1: 登録した key を、名前から引ける形に写す
	byName := map[string]string{}
	maps.Copy(byName, saved)

	// Step 2: 前置きが付き、名前と値が空でない環境変数だけを、名前を小文字にして上書きする
	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		name, ok := strings.CutPrefix(name, KeyEnvPrefix)
		if !ok || name == "" || value == "" {
			continue
		}
		byName[strings.ToLower(name)] = value
	}

	// Step 3: 名前の順に並べる
	keys := make([]Key, 0, len(byName))
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		keys = append(keys, Key{Name: name, Value: byName[name]})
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

// Fetch は key ごとに usage API を並行に呼び、opencode-go の Service を返す。
func (p Provider) Fetch(ctx context.Context) report.Service {
	keys, url := p.keys, p.url
	if len(keys) == 0 {
		return report.Service{Name: "opencode-go", Error: "no API key: run au account add opencode-go <NAME> or set " + KeyEnvPrefix + "<NAME>"}
	}
	accounts := make([]report.Account, len(keys))
	var wg sync.WaitGroup
	for i, key := range keys {
		wg.Go(func() { accounts[i] = account(ctx, url, key) })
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
