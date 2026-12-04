package codex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

// Orca の codex の provider（stablyai/orca の src/main/rate-limits/providers/codex）と同じ endpoint と header にそろえる
const usageURL = "https://chatgpt.com/backend-api/wham/usage"

var client = &http.Client{Timeout: 10 * time.Second}

// Provider は codex の home の dir（CODEX_HOME）ごとに、ChatGPT の usage API を呼ぶ。
type Provider struct {
	dirs []string
	url  string
}

// New は system の dir・Orca のアカウント別の dir・extra を探す Provider を返す。
// 1. system の dir（CODEX_HOME か ~/.codex）と Orca の codex-accounts/*/home のうち、auth.json があるものを並べる
// 2. extra は auth.json が無くても並べ、無ければそれを表示する
func New(home string, orcaDataDirs, extra []string) Provider {
	system := os.Getenv("CODEX_HOME")
	if system == "" {
		system = filepath.Join(home, ".codex")
	}
	system = filepath.Clean(system)

	// Step 1: system の dir と Orca の codex-accounts/*/home のうち、auth.json があるものを並べる
	candidates := []string{system}
	for _, d := range orcaDataDirs {
		accounts, _ := filepath.Glob(filepath.Join(d, "codex-accounts", "*", "home"))
		candidates = append(candidates, accounts...)
	}
	var dirs []string
	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, "auth.json")); err == nil {
			dirs = append(dirs, dir)
		}
	}

	// Step 2: extra は auth.json が無くても並べ、無ければそれを表示する
	for _, d := range extra {
		if d = filepath.Clean(d); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return Provider{dirs: dirs, url: usageURL}
}

// Fetch は dir ごとに usage API を並行に呼び、codex の Service を返す。
func (p Provider) Fetch(ctx context.Context) report.Service {
	if len(p.dirs) == 0 {
		return report.Service{Name: "codex", Error: "no signed-in codex home found; add one with --codex-dir"}
	}
	accounts := make([]report.Account, len(p.dirs))
	var wg sync.WaitGroup
	for i, dir := range p.dirs {
		wg.Go(func() { accounts[i] = p.account(ctx, dir) })
	}
	wg.Wait()
	return report.Service{Name: "codex", Accounts: accounts}
}

type authFile struct {
	Tokens *struct {
		AccessToken string `json:"access_token"`
		AccountID   string `json:"account_id"`
		IDToken     string `json:"id_token"`
	} `json:"tokens"`
}

type usageWindow struct {
	UsedPercent        *float64 `json:"used_percent"`
	LimitWindowSeconds float64  `json:"limit_window_seconds"`
	ResetAt            float64  `json:"reset_at"`
}

type usageResponse struct {
	PlanType  string `json:"plan_type"`
	RateLimit *struct {
		PrimaryWindow   *usageWindow `json:"primary_window"`
		SecondaryWindow *usageWindow `json:"secondary_window"`
	} `json:"rate_limit"`
	SpendControl *struct {
		IndividualLimit *struct {
			RemainingPercent *float64 `json:"remaining_percent"`
			ResetAt          float64  `json:"reset_at"`
		} `json:"individual_limit"`
	} `json:"spend_control"`
}

// account は 1 つの dir の token で usage API を呼び、枠か、表示する失敗の文を返す。
// token は読むだけで、更新も書き戻しもしない。Orca と同じく、401 で期限切れとみなす。
// 1. ChatGPT の token を読めなければ、ログインしていないとして返す
// 2. 届かなければ通信の失敗として返す
// 3. 401 は token の期限切れか取り消しとして返す
// 4. それ以外の失敗の応答は HTTP の status を返す
// 5. 成功の応答から plan と 5h・weekly の枠を読み、どちらも無ければ月の上限を読む
func (p Provider) account(ctx context.Context, dir string) report.Account {
	account := report.Account{Name: dir}

	// Step 1: ChatGPT の token を読めなければ、ログインしていないとして返す
	tokens, err := readTokens(dir)
	if err != nil {
		account.Error = err.Error()
		return account
	}
	if email := idTokenEmail(tokens.IDToken); email != "" {
		account.Name = email
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		account.Error = err.Error()
		return account
	}
	req.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	req.Header.Set("User-Agent", "codex-cli")
	req.Header.Set("OpenAI-Beta", "codex-1")
	req.Header.Set("originator", "Codex Desktop")
	if tokens.AccountID != "" {
		req.Header.Set("ChatGPT-Account-Id", tokens.AccountID)
	}
	res, err := client.Do(req)

	// Step 2: 届かなければ通信の失敗として返す
	if err != nil {
		account.Error = fmt.Sprintf("could not reach chatgpt.com: %v", err)
		return account
	}
	defer res.Body.Close()

	switch {
	// Step 3: 401 は token の期限切れか取り消しとして返す
	case res.StatusCode == http.StatusUnauthorized:
		account.Error = "ChatGPT token expired or revoked (HTTP 401); run codex with this home to sign in again"
		return account
	// Step 4: それ以外の失敗の応答は HTTP の status を返す
	case res.StatusCode != http.StatusOK:
		account.Error = fmt.Sprintf("chatgpt.com answered HTTP %d", res.StatusCode)
		return account
	}

	// Step 5: 成功の応答から plan と 5h・weekly の枠を読み、どちらも無ければ月の上限を読む
	var body usageResponse
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		account.Error = fmt.Sprintf("unexpected response from chatgpt.com: %v", err)
		return account
	}
	account.Plan = body.PlanType
	account.Windows = windows(body)
	if len(account.Windows) == 0 {
		account.Error = "unexpected response from chatgpt.com: no usage windows"
	}
	return account
}

type tokens struct {
	AccessToken, AccountID, IDToken string
}

// readTokens は dir の auth.json から ChatGPT の token を読む。API key のログインは access token が無く、usage も無い
func readTokens(dir string) (tokens, error) {
	b, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return tokens{}, errors.New("not signed in: no auth.json")
	}
	if err != nil {
		return tokens{}, err
	}
	var auth authFile
	if err := json.Unmarshal(b, &auth); err != nil || auth.Tokens == nil || auth.Tokens.AccessToken == "" {
		return tokens{}, errors.New("no ChatGPT sign-in in auth.json; API key sign-ins have no usage limits")
	}
	return tokens{auth.Tokens.AccessToken, auth.Tokens.AccountID, auth.Tokens.IDToken}, nil
}

// idTokenEmail は id_token の payload の email を返す。表示名にだけ使うので、署名は確かめない
func idTokenEmail(idToken string) string {
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Email string `json:"email"`
	}
	_ = json.Unmarshal(payload, &claims)
	return claims.Email
}

// 古い codex は枠の長さが 1 分ずれるので、Orca と同じく 1 分の差は同じ枠とみなす
const (
	sessionMinutes   = 300
	weeklyMinutes    = 10080
	toleranceMinutes = 1
)

// kind は枠を長さで 5h・weekly・unknown に分け、使用率の無い枠は空にする。
func kind(w *usageWindow) string {
	if w == nil || w.UsedPercent == nil {
		return ""
	}
	minutes := math.Ceil(w.LimitWindowSeconds / 60)
	switch {
	case math.Abs(minutes-sessionMinutes) <= toleranceMinutes:
		return "5h"
	case math.Abs(minutes-weeklyMinutes) <= toleranceMinutes:
		return "weekly"
	default:
		return "unknown"
	}
}

// windows は応答の 2 つの枠を、長さで 5h と weekly に分けて並べる。
// 1. 長さが 5h か weekly に合う枠を、それぞれ最初の 1 つだけ取る
// 2. どちらでもない長さの枠は、Orca と同じく primary を 5h、secondary を weekly とみなす
// 3. 5h も weekly も無ければ、workspace の席ごとの月の上限を monthly にする
func windows(body usageResponse) []report.Window {
	var primary, secondary *usageWindow
	if body.RateLimit != nil {
		primary, secondary = body.RateLimit.PrimaryWindow, body.RateLimit.SecondaryWindow
	}

	// Step 1: 長さが 5h か weekly に合う枠を、それぞれ最初の 1 つだけ取る
	var session, weekly *usageWindow
	for _, w := range []*usageWindow{primary, secondary} {
		switch kind(w) {
		case "5h":
			if session == nil {
				session = w
			}
		case "weekly":
			if weekly == nil {
				weekly = w
			}
		}
	}

	// Step 2: どちらでもない長さの枠は、Orca と同じく primary を 5h、secondary を weekly とみなす
	if session == nil && kind(primary) == "unknown" {
		session = primary
	}
	if weekly == nil && kind(secondary) == "unknown" {
		weekly = secondary
	}
	var out []report.Window
	for _, w := range []struct {
		name string
		w    *usageWindow
	}{{"5h", session}, {"weekly", weekly}} {
		if w.w != nil {
			out = append(out, report.Window{Name: w.name, UsedPercent: clamp(*w.w.UsedPercent), ResetsAt: unix(w.w.ResetAt)})
		}
	}

	// Step 3: 5h も weekly も無ければ、workspace の席ごとの月の上限を monthly にする
	if len(out) == 0 && body.SpendControl != nil && body.SpendControl.IndividualLimit != nil && body.SpendControl.IndividualLimit.RemainingPercent != nil {
		limit := body.SpendControl.IndividualLimit
		out = append(out, report.Window{Name: "monthly", UsedPercent: clamp(100 - *limit.RemainingPercent), ResetsAt: unix(limit.ResetAt)})
	}
	return out
}

func clamp(percent float64) float64 {
	return min(100, max(0, percent))
}

// unix は codex の秒の時刻を time にし、0 以下は時刻なしにする。
func unix(seconds float64) *time.Time {
	if seconds <= 0 {
		return nil
	}
	t := time.Unix(int64(seconds), 0)
	return &t
}
