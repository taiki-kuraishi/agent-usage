package claude

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

// Orca の claude の provider（stablyai/orca の src/main/rate-limits/providers/claude）と同じ endpoint と header にそろえる
const usageURL = "https://api.anthropic.com/api/oauth/usage"

var client = &http.Client{Timeout: 10 * time.Second}

// Provider は claude の設定の dir（CLAUDE_CONFIG_DIR）ごとに、OAuth の usage API を呼ぶ。
type Provider struct {
	dirs      []string
	system    string
	homeState string
	url       string
}

// New は system の dir・Orca のアカウント別の dir・extra を探す Provider を返す。
// 1. system の dir（CLAUDE_CONFIG_DIR か ~/.claude）と Orca の claude-profiles/*/home のうち、ログインの跡があるものを並べる
// 2. extra は跡が無くても並べ、token が無ければそれを表示する
func New(home string, orcaDataDirs, extra []string) Provider {
	system, homeState := os.Getenv("CLAUDE_CONFIG_DIR"), ""
	if system == "" {
		system, homeState = filepath.Join(home, ".claude"), filepath.Join(home, ".claude.json")
	}
	system = filepath.Clean(system)

	// Step 1: system の dir と Orca の claude-profiles/*/home のうち、ログインの跡があるものを並べる
	candidates := []string{system}
	for _, d := range orcaDataDirs {
		profiles, _ := filepath.Glob(filepath.Join(d, "claude-profiles", "*", "home"))
		candidates = append(candidates, profiles...)
	}
	var dirs []string
	for _, dir := range candidates {
		if signedIn(dir) {
			dirs = append(dirs, dir)
		}
	}

	// Step 2: extra は跡が無くても並べ、token が無ければそれを表示する
	for _, d := range extra {
		if d = filepath.Clean(d); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return Provider{dirs: dirs, system: system, homeState: homeState, url: usageURL}
}

// signedIn は dir にログインの跡があるかを返す。macOS では token が Keychain にあって file が無いので、dir があれば跡とみなす
func signedIn(dir string) bool {
	if runtime.GOOS != "darwin" {
		dir = filepath.Join(dir, ".credentials.json")
	}
	_, err := os.Stat(dir)
	return err == nil
}

// Fetch は dir ごとに usage API を並行に呼び、claude の Service を返す。
func (p Provider) Fetch(ctx context.Context) report.Service {
	if len(p.dirs) == 0 {
		return report.Service{Name: "claude", Error: "no signed-in claude config dir found; add one with --claude-dir"}
	}
	accounts := make([]report.Account, len(p.dirs))
	var wg sync.WaitGroup
	for i, dir := range p.dirs {
		wg.Go(func() { accounts[i] = p.account(ctx, dir) })
	}
	wg.Wait()
	return report.Service{Name: "claude", Accounts: accounts}
}

type credentials struct {
	ClaudeAiOauth *struct {
		AccessToken      string `json:"accessToken"`
		SubscriptionType string `json:"subscriptionType"`
		RateLimitTier    string `json:"rateLimitTier"`
	} `json:"claudeAiOauth"`
}

type usageWindow struct {
	Utilization    *float64 `json:"utilization"`
	UsedPercentage *float64 `json:"used_percentage"`
	ResetsAt       any      `json:"resets_at"`
}

type usageResponse struct {
	FiveHour      *usageWindow `json:"five_hour"`
	SevenDay      *usageWindow `json:"seven_day"`
	FableWeekly   *usageWindow `json:"fable_weekly"`
	FableSevenDay *usageWindow `json:"fable_seven_day"`
	SevenDayFable *usageWindow `json:"seven_day_fable"`
	Limits        []struct {
		Kind     string   `json:"kind"`
		Percent  *float64 `json:"percent"`
		ResetsAt any      `json:"resets_at"`
		Scope    *struct {
			Model *struct {
				DisplayName string `json:"display_name"`
			} `json:"model"`
		} `json:"scope"`
	} `json:"limits"`
}

// account は 1 つの dir の token で usage API を呼び、枠か、表示する失敗の文を返す。
// token は読むだけで、更新も書き戻しもしない。Orca と同じく、期限の時刻では判断せず、401 で期限切れとみなす。
// 1. token を読めなければ、ログインしていないとして返す
// 2. 届かなければ通信の失敗として返す
// 3. 401 は token の期限切れか取り消しとして返す
// 4. それ以外の失敗は、応答の error.message か HTTP の status を返す
// 5. 成功の応答から 5h・weekly・fable weekly の枠を読む
func (p Provider) account(ctx context.Context, dir string) report.Account {
	account := report.Account{Name: p.displayName(dir)}

	// Step 1: token を読めなければ、ログインしていないとして返す
	creds, err := p.readCredentials(dir)
	if err != nil {
		account.Error = err.Error()
		return account
	}
	oauth := creds.ClaudeAiOauth
	account.Plan = plan(oauth.SubscriptionType, oauth.RateLimitTier)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		account.Error = err.Error()
		return account
	}
	req.Header.Set("Authorization", "Bearer "+oauth.AccessToken)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("User-Agent", "claude-code/2.1.0")
	res, err := client.Do(req)

	// Step 2: 届かなければ通信の失敗として返す
	if err != nil {
		account.Error = fmt.Sprintf("could not reach api.anthropic.com: %v", err)
		return account
	}
	defer res.Body.Close()

	switch {
	// Step 3: 401 は token の期限切れか取り消しとして返す
	case res.StatusCode == http.StatusUnauthorized:
		account.Error = "OAuth token expired or revoked; run claude with this config dir to sign in again"
		return account
	// Step 4: それ以外の失敗は、応答の error.message か HTTP の status を返す
	case res.StatusCode != http.StatusOK:
		var body struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		account.Error = fmt.Sprintf("api.anthropic.com answered HTTP %d", res.StatusCode)
		if json.NewDecoder(res.Body).Decode(&body) == nil && body.Error.Message != "" {
			account.Error += ": " + body.Error.Message
		}
		return account
	}

	// Step 5: 成功の応答から 5h・weekly・fable weekly の枠を読む
	var body usageResponse
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		account.Error = fmt.Sprintf("unexpected response from api.anthropic.com: %v", err)
		return account
	}
	account.Windows = windows(body)
	if len(account.Windows) == 0 {
		account.Error = "unexpected response from api.anthropic.com: no usage windows"
	}
	return account
}

// readCredentials は dir の OAuth の token を、macOS では Keychain から、Keychain に無いかそれ以外の OS では .credentials.json から読む。
func (p Provider) readCredentials(dir string) (credentials, error) {
	// 付けない古い名前は既定の dir のログインなので、CLAUDE_CONFIG_DIR で別の dir を指したときは引かない（別のアカウントの token を読まないため）
	raw := readKeychain(dir, dir == p.system && p.homeState != "")
	if raw == nil {
		b, err := os.ReadFile(filepath.Join(dir, ".credentials.json"))
		if errors.Is(err, fs.ErrNotExist) {
			return credentials{}, errors.New("not signed in: no OAuth token found")
		}
		if err != nil {
			return credentials{}, err
		}
		raw = b
	}
	var creds credentials
	if err := json.Unmarshal(raw, &creds); err != nil || creds.ClaudeAiOauth == nil || creds.ClaudeAiOauth.AccessToken == "" {
		return credentials{}, errors.New("not signed in: no OAuth token in the stored credentials")
	}
	return creds, nil
}

var keychainUser = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// readKeychain は macOS の Keychain から dir の token を読む（Orca の src/main/claude-accounts/runtime-auth/keychain.ts と同じ名前で引く）。
// Claude Code 2.1 以降は、dir の sha256 の先頭 8 文字を service の名前に付ける。legacy なら、付けない古い名前も引く。
// shortcut: Orca が引く symlink の実体の path の名前は引かない。symlink の dir で token が見つからないと言われたら足す
func readKeychain(dir string, legacy bool) []byte {
	if runtime.GOOS != "darwin" {
		return nil
	}
	user := os.Getenv("USER")
	if !keychainUser.MatchString(user) {
		user = "claude-code-user"
	}
	sum := sha256.Sum256([]byte(norm.NFC.String(dir)))
	services := []string{"Claude Code-credentials-" + hex.EncodeToString(sum[:])[:8]}
	if legacy {
		services = append(services, "Claude Code-credentials")
	}
	for _, service := range services {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		out, err := exec.CommandContext(ctx, "security", "find-generic-password", "-a", user, "-s", service, "-w").Output()
		cancel()
		if err == nil {
			return out
		}
	}
	return nil
}

// displayName は Claude Code が書いた .claude.json の email を返し、無ければ dir を返す。
// CLAUDE_CONFIG_DIR が無いとき、Claude Code は system の .claude.json を dir ではなく home に書くので、そちらも見る。
func (p Provider) displayName(dir string) string {
	files := []string{filepath.Join(dir, ".claude.json")}
	if dir == p.system && p.homeState != "" {
		files = append(files, p.homeState)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var config struct {
			OAuthAccount struct {
				EmailAddress string `json:"emailAddress"`
			} `json:"oauthAccount"`
		}
		if json.Unmarshal(b, &config) == nil && config.OAuthAccount.EmailAddress != "" {
			return config.OAuthAccount.EmailAddress
		}
	}
	return dir
}

var maxTier = regexp.MustCompile(`(?i)(?:^|_)max_(\d+x)$`)

// plan は Orca と同じく、max の倍率だけを rateLimitTier で補う（team の tier は plan を表さない）。
func plan(subscription, tier string) string {
	if m := maxTier.FindStringSubmatch(tier); strings.EqualFold(subscription, "max") && m != nil {
		return "max_" + strings.ToLower(m[1])
	}
	return subscription
}

// windows は usage の応答から 5h・weekly・fable weekly の枠を並べる。
// fable は Orca と同じく limits の weekly_scoped を先に見て、無ければ fable_weekly・fable_seven_day・seven_day_fable の順に見る。
func windows(body usageResponse) []report.Window {
	var out []report.Window
	add := func(name string, percent *float64, resetsAt any) {
		out = append(out, report.Window{Name: name, UsedPercent: min(100, max(0, *percent)), ResetsAt: resetTime(resetsAt)})
	}
	percent := func(w *usageWindow) *float64 {
		switch {
		case w == nil:
			return nil
		case w.Utilization != nil:
			return w.Utilization
		default:
			return w.UsedPercentage
		}
	}
	for _, w := range []struct {
		name string
		w    *usageWindow
	}{{"5h", body.FiveHour}, {"weekly", body.SevenDay}} {
		if p := percent(w.w); p != nil {
			add(w.name, p, w.w.ResetsAt)
		}
	}
	for _, l := range body.Limits {
		if l.Kind == "weekly_scoped" && l.Percent != nil && l.Scope != nil && l.Scope.Model != nil && strings.EqualFold(strings.TrimSpace(l.Scope.Model.DisplayName), "fable") {
			add("fable weekly", l.Percent, l.ResetsAt)
			return out
		}
	}
	for _, w := range []*usageWindow{body.FableWeekly, body.FableSevenDay, body.SevenDayFable} {
		if p := percent(w); p != nil {
			add("fable weekly", p, w.ResetsAt)
			break
		}
	}
	return out
}

// resetTime は resets_at を時刻にする。Orca と同じく、文字列の日時と、秒かミリ秒の数（1e10 より大きければミリ秒）を受ける
func resetTime(v any) *time.Time {
	var t time.Time
	switch v := v.(type) {
	case float64:
		t = epoch(v)
	case string:
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			t = epoch(n)
		} else if t, err = time.Parse(time.RFC3339Nano, v); err != nil {
			return nil
		}
	default:
		return nil
	}
	return &t
}

func epoch(n float64) time.Time {
	if n > 1e10 {
		return time.UnixMilli(int64(n))
	}
	return time.Unix(int64(n), 0)
}
