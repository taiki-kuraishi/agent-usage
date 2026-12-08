package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

// requests は codex app-server に、agent-usage の名前で initialize してから account と rate limit を聞く。
var requests = func() []byte {
	info, _ := json.Marshal(map[string]string{"name": "agent-usage", "version": version()})
	return []byte(`{"id":1,"method":"initialize","params":{"clientInfo":` + string(info) + "}}\n" +
		`{"method":"initialized"}` + "\n" +
		`{"id":2,"method":"account/read","params":{}}` + "\n" +
		`{"id":3,"method":"account/rateLimits/read"}` + "\n")
}()

// responses は requests のうち、応答のある要求の数。
const responses = 3

// version は go install で入れた au の版を返す。手元の build では (devel) になる
func version() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return "(devel)"
}

// Provider は codex の home の dir（CODEX_HOME）ごとに、codex app-server に rate limit を聞く。
type Provider struct {
	dirs []string
	run  func(ctx context.Context, dir string, requests []byte) ([]byte, error)
}

// New は system の dir と extra を読む Provider を返す。
// 1. system の dir（CODEX_HOME か ~/.codex）は、auth.json があるときだけ並べる
// 2. extra は auth.json が無くても並べ、ログインしていなければそれを表示する
func New(home string, extra []string) Provider {
	system := os.Getenv("CODEX_HOME")
	if system == "" {
		system = filepath.Join(home, ".codex")
	}
	system = filepath.Clean(system)

	// Step 1: system の dir は、auth.json があるときだけ並べる
	var dirs []string
	if _, err := os.Stat(filepath.Join(system, "auth.json")); err == nil {
		dirs = append(dirs, system)
	}

	// Step 2: extra は auth.json が無くても並べ、ログインしていなければそれを表示する
	for _, d := range extra {
		if d = filepath.Clean(d); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return Provider{dirs: dirs, run: runAppServer}
}

// Command は CODEX_HOME を dir にした codex を返す。
func Command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "codex", args...)
	cmd.Env = append(os.Environ(), "CODEX_HOME="+dir)
	return cmd
}

// runAppServer は Command の codex app-server に requests を送り、全ての応答が届くまでの stdout を返す。
// app-server は stdin が閉じると応答を待たずに終わるので、応答が届くまで stdin を開けておく
func runAppServer(ctx context.Context, dir string, requests []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := Command(ctx, dir, "app-server")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	if _, err := stdin.Write(requests); err != nil {
		_ = cmd.Wait()
		return nil, err
	}

	var out []byte
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(nil, 1<<20)
	for answered := 0; answered < responses && scanner.Scan(); {
		var m struct {
			ID     *int   `json:"id"`
			Method string `json:"method"`
		}
		if json.Unmarshal(scanner.Bytes(), &m) == nil && m.ID != nil && m.Method == "" {
			answered++
		}
		out = append(append(out, scanner.Bytes()...), '\n')
	}
	stdin.Close()
	return out, cmd.Wait()
}

// Layout は dir ごとの account を並べる。
func (p Provider) Layout() usage.Layout {
	return usage.Layout{Service: "codex", Accounts: p.dirs}
}

// Fetch は dir ごとに codex app-server を並行に動かし、取れた account から done に渡して、codex の Service を返す。
func (p Provider) Fetch(ctx context.Context, done func(int, report.Account)) report.Service {
	if len(p.dirs) == 0 {
		return report.Service{Name: "codex", Error: "no signed-in codex home found; sign in with au account add codex <NAME>"}
	}
	accounts := make([]report.Account, len(p.dirs))
	var wg sync.WaitGroup
	for i, dir := range p.dirs {
		wg.Go(func() { accounts[i] = p.account(ctx, dir); done(i, accounts[i]) })
	}
	wg.Wait()
	return report.Service{Name: "codex", Accounts: accounts}
}

type usageWindow struct {
	UsedPercent        *float64 `json:"usedPercent"`
	WindowDurationMins float64  `json:"windowDurationMins"`
	ResetsAt           float64  `json:"resetsAt"`
}

type rateLimits struct {
	Primary         *usageWindow `json:"primary"`
	Secondary       *usageWindow `json:"secondary"`
	IndividualLimit *struct {
		RemainingPercent *float64 `json:"remainingPercent"`
		ResetsAt         float64  `json:"resetsAt"`
	} `json:"individualLimit"`
}

type response struct {
	ID     int `json:"id"`
	Result *struct {
		Account *struct {
			Type     string `json:"type"`
			Email    string `json:"email"`
			PlanType string `json:"planType"`
		} `json:"account"`
		RateLimits *rateLimits `json:"rateLimits"`
	} `json:"result"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// account は 1 つの dir の codex app-server に account と rate limit を聞き、枠か、表示する失敗の文を返す。
// 1. account と rate limit の応答が無ければ、app-server の失敗として返す
// 2. account を読めないか、ChatGPT でログインしていなければ、その理由を返す
// 3. rate limit の応答がエラーなら、401 は期限切れとして、それ以外は app-server の文の 1 行目を返す
// 4. 成功の応答から plan と 5h・weekly の枠を読み、どちらも無ければ月の上限を読む
func (p Provider) account(ctx context.Context, dir string) report.Account {
	account := report.Account{Name: dir}

	// Step 1: account と rate limit の応答が無ければ、app-server の失敗として返す
	out, err := p.run(ctx, dir, requests)
	var read, limits *response
	for line := range bytes.Lines(out) {
		var r response
		if json.Unmarshal(line, &r) != nil {
			continue
		}
		switch r.ID {
		case 2:
			read = &r
		case 3:
			limits = &r
		}
	}
	if read == nil || limits == nil {
		switch {
		case errors.Is(err, exec.ErrNotFound):
			account.Error = "codex not found in PATH"
		case err != nil:
			account.Error = fmt.Sprintf("codex app-server did not answer: %v", err)
		default:
			account.Error = "codex app-server did not answer"
		}
		return account
	}

	// Step 2: account を読めないか、ChatGPT でログインしていなければ、その理由を返す
	switch {
	case read.Error != nil:
		first, _, _ := strings.Cut(read.Error.Message, "\n")
		account.Error = "codex could not read the account: " + first
		return account
	case read.Result == nil || read.Result.Account == nil:
		account.Error = "not signed in; sign in with au account add codex <NAME>, or run codex login with this home"
		return account
	case read.Result.Account.Type != "chatgpt":
		account.Error = fmt.Sprintf("signed in with %s, not ChatGPT; only ChatGPT sign-ins have usage limits", read.Result.Account.Type)
		return account
	}
	if read.Result.Account.Email != "" {
		account.Name = read.Result.Account.Email
	}
	account.Plan = read.Result.Account.PlanType

	// Step 3: rate limit の応答がエラーなら、401 は期限切れとして、それ以外は app-server の文の 1 行目を返す
	if limits.Error != nil || limits.Result == nil || limits.Result.RateLimits == nil {
		account.Error = "unexpected answer from codex app-server: no rate limits"
		if limits.Error != nil {
			account.Error = rateLimitsError(limits.Error.Message)
		}
		return account
	}

	// Step 4: 成功の応答から 5h・weekly の枠を読み、どちらも無ければ月の上限を読む
	account.Windows = windows(*limits.Result.RateLimits)
	if len(account.Windows) == 0 {
		account.Error = "unexpected answer from codex app-server: no usage windows"
	}
	return account
}

// rateLimitsError は app-server の rate limit のエラーの文を、表示する 1 行にする。
// app-server は backend の応答を「401 Unauthorized; content-type=…; body={…」と文に埋めて返すので、401 は文から見分ける
func rateLimitsError(message string) string {
	if strings.Contains(message, "401 Unauthorized") {
		return "ChatGPT sign-in expired or revoked; sign in again with au account add codex <NAME>, or run codex login with this home"
	}
	first, _, _ := strings.Cut(message, "\n")
	return "codex could not read rate limits: " + first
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
	switch {
	case math.Abs(w.WindowDurationMins-sessionMinutes) <= toleranceMinutes:
		return "5h"
	case math.Abs(w.WindowDurationMins-weeklyMinutes) <= toleranceMinutes:
		return "weekly"
	default:
		return "unknown"
	}
}

// windows は rate limit の 2 つの枠を、長さで 5h と weekly に分けて並べる。
// 1. 長さが 5h か weekly に合う枠を、それぞれ最初の 1 つだけ取る
// 2. どちらでもない長さの枠は、Orca と同じく primary を 5h、secondary を weekly とみなす
// 3. 5h も weekly も無ければ、workspace の席ごとの月の上限を monthly にする
func windows(limits rateLimits) []report.Window {
	primary, secondary := limits.Primary, limits.Secondary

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
			out = append(out, report.Window{Name: w.name, UsedPercent: clamp(*w.w.UsedPercent), ResetsAt: unix(w.w.ResetsAt)})
		}
	}

	// Step 3: 5h も weekly も無ければ、workspace の席ごとの月の上限を monthly にする
	if len(out) == 0 && limits.IndividualLimit != nil && limits.IndividualLimit.RemainingPercent != nil {
		limit := limits.IndividualLimit
		out = append(out, report.Window{Name: "monthly", UsedPercent: clamp(100 - *limit.RemainingPercent), ResetsAt: unix(limit.ResetsAt)})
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
