package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

// /usage の数値は、stream-json の assistant の行の usage_report にだけ構造のまま載る（json の出力は result の文章だけ）。
// --watch では 30 秒ごとに動かすので、そのたびに session の記録が増えたり、user の MCP server と hook が起動したりしないようにする
var usageArgs = []string{"-p", "/usage", "--output-format", "stream-json", "--verbose", "--no-session-persistence", "--strict-mcp-config", "--settings", `{"disableAllHooks":true}`}

// Provider は claude の設定の dir（CLAUDE_CONFIG_DIR）ごとに、Claude Code の /usage で usage を読む。
type Provider struct {
	dirs   []string
	system string
	// run は configDir が空なら環境の CLAUDE_CONFIG_DIR のまま、空でなければその dir で claude を動かす
	run func(ctx context.Context, configDir string, args ...string) ([]byte, error)
}

// New は system の dir と extra を読む Provider を返す。
// 1. system の dir（CLAUDE_CONFIG_DIR か ~/.claude）は、ログインの跡があるときだけ並べる
// 2. extra は跡が無くても並べ、ログインしていなければそれを表示する
func New(home string, extra []string) Provider {
	system := os.Getenv("CLAUDE_CONFIG_DIR")
	if system == "" {
		system = filepath.Join(home, ".claude")
	}
	system = filepath.Clean(system)

	// Step 1: system の dir は、ログインの跡があるときだけ並べる
	var dirs []string
	if signedIn(system) {
		dirs = append(dirs, system)
	}

	// Step 2: extra は跡が無くても並べ、ログインしていなければそれを表示する
	for _, d := range extra {
		if d = filepath.Clean(d); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return Provider{dirs: dirs, system: system, run: runClaude}
}

// signedIn は dir にログインの跡があるかを返す。macOS では token が Keychain にあって file が無いので、dir があれば跡とみなす
func signedIn(dir string) bool {
	if runtime.GOOS != "darwin" {
		dir = filepath.Join(dir, ".credentials.json")
	}
	_, err := os.Stat(dir)
	return err == nil
}

// 環境の API key や token は dir のログインより優先され、どの dir でも同じ認証で動くことになるので、claude には渡さない
var authEnv = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"}

// Command は、環境の API key と token を除いた claude を返す。configDir が空なら環境の CLAUDE_CONFIG_DIR のまま、空でなければその dir で動かす。
// system の dir に CLAUDE_CONFIG_DIR を付けると、Claude Code は ~/.claude.json と macOS の Keychain の古い名前を読まなくなるので、system の dir は空で渡す
func Command(ctx context.Context, configDir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(authEnv, name)
	})
	if configDir != "" {
		cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+configDir)
	}
	return cmd
}

// runClaude は claude を Command で動かし、stdout を返す。
func runClaude(ctx context.Context, configDir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return Command(ctx, configDir, args...).Output()
}

// Layout は dir ごとの account を並べる。
func (p Provider) Layout() usage.Layout {
	return usage.Layout{Service: "claude", Accounts: p.dirs}
}

// Fetch は dir ごとに claude を並行に動かし、取れた account から done に渡して、claude の Service を返す。
func (p Provider) Fetch(ctx context.Context, done func(int, report.Account)) report.Service {
	if len(p.dirs) == 0 {
		return report.Service{Name: "claude", Error: "no signed-in claude config dir found; sign in with au account add claude <NAME>"}
	}
	accounts := make([]report.Account, len(p.dirs))
	var wg sync.WaitGroup
	for i, dir := range p.dirs {
		wg.Go(func() { accounts[i] = p.account(ctx, dir); done(i, accounts[i]) })
	}
	wg.Wait()
	return report.Service{Name: "claude", Accounts: accounts}
}

type authStatus struct {
	LoggedIn         bool   `json:"loggedIn"`
	Email            string `json:"email"`
	SubscriptionType string `json:"subscriptionType"`
	PlanTier         string `json:"planTier"`
}

type limit struct {
	Kind     string   `json:"kind"`
	Percent  *float64 `json:"percent"`
	ResetsAt string   `json:"resets_at"`
	Scope    *struct {
		Model *struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
	} `json:"scope"`
}

type streamLine struct {
	UsageReport *struct {
		RateLimits *struct {
			Limits []limit `json:"limits"`
		} `json:"rate_limits"`
	} `json:"usage_report"`
}

// account は 1 つの dir で claude auth status と /usage を動かし、枠か、表示する失敗の文を返す。
// 1. auth status の JSON を読めなければ、その理由を返す（ログインしていないときも JSON を出して 1 で終わる）
// 2. ログインしていなければ、/usage を動かさずに返す
// 3. /usage の出力に usage_report の行が無ければ、読めないとして返す
// 4. usage_report の知っている枠を並べ、1 つも無ければ読めないとして返す
func (p Provider) account(ctx context.Context, dir string) report.Account {
	account := report.Account{Name: dir}
	configDir := dir
	if dir == p.system {
		configDir = ""
	}

	// Step 1: auth status の JSON を読めなければ、その理由を返す
	out, err := p.run(ctx, configDir, "auth", "status", "--json")
	var status authStatus
	if json.Unmarshal(out, &status) != nil {
		account.Error = failure("claude auth status", err)
		return account
	}

	// Step 2: ログインしていなければ、/usage を動かさずに返す
	if !status.LoggedIn {
		account.Error = "not signed in; sign in with au account add claude <NAME>, or run claude with this config dir"
		return account
	}
	if status.Email != "" {
		account.Name = status.Email
	}
	account.Plan = plan(status.SubscriptionType, status.PlanTier)

	// Step 3: /usage の出力に usage_report の行が無ければ、読めないとして返す
	out, err = p.run(ctx, configDir, usageArgs...)
	var limits []limit
	for line := range bytes.Lines(out) {
		var l streamLine
		if json.Unmarshal(line, &l) == nil && l.UsageReport != nil && l.UsageReport.RateLimits != nil {
			limits = l.UsageReport.RateLimits.Limits
			break
		}
	}
	if limits == nil {
		account.Error = "claude /usage showed no plan usage; sign in again with au account add claude <NAME> or with this config dir, or update claude"
		if err != nil {
			account.Error = failure("claude /usage", err)
		}
		return account
	}

	// Step 4: usage_report の知っている枠を並べ、1 つも無ければ読めないとして返す
	account.Windows = windows(limits)
	if len(account.Windows) == 0 {
		account.Error = "unexpected output from claude /usage: no known usage windows"
	}
	return account
}

// failure は claude を動かせなかったか、出力を読めなかった理由の文を返す。
// 1. claude が PATH に無ければ、そう返す
// 2. 0 で終わったのに出力を読めなければ、出力が想定と違うとして返す
// 3. それ以外は、終了の状態と stderr の 1 行目を返す
func failure(command string, err error) string {
	// Step 1: claude が PATH に無ければ、そう返す
	if errors.Is(err, exec.ErrNotFound) {
		return "claude not found in PATH"
	}

	// Step 2: 0 で終わったのに出力を読めなければ、出力が想定と違うとして返す
	if err == nil {
		return "unexpected output from " + command
	}

	// Step 3: それ以外は、終了の状態と stderr の 1 行目を返す
	message := fmt.Sprintf("%s failed: %v", command, err)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if first, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n"); first != "" {
			message += ": " + first
		}
	}
	return message
}

var multiplier = regexp.MustCompile(`^[a-z]+_\d+x$`)

// plan は subscriptionType を返し、planTier が倍率付き（max_5x など）ならそちらを返す。倍率の無い planTier（other・max_other）は plan を表さない
func plan(subscription, tier string) string {
	if multiplier.MatchString(tier) {
		return tier
	}
	return subscription
}

// windows は usage_report の枠のうち、session・weekly_all・model ごとの weekly_scoped だけを 5h・weekly・<model> weekly として並べる。
func windows(limits []limit) []report.Window {
	var out []report.Window
	for _, l := range limits {
		var name string
		switch {
		case l.Percent == nil:
			continue
		case l.Kind == "session":
			name = "5h"
		case l.Kind == "weekly_all":
			name = "weekly"
		case l.Kind == "weekly_scoped" && l.Scope != nil && l.Scope.Model != nil && l.Scope.Model.DisplayName != "":
			name = strings.ToLower(l.Scope.Model.DisplayName) + " weekly"
		default:
			continue
		}
		w := report.Window{Name: name, UsedPercent: min(100, max(0, *l.Percent))}
		if t, err := time.Parse(time.RFC3339Nano, l.ResetsAt); err == nil {
			w.ResetsAt = &t
		}
		out = append(out, w)
	}
	return out
}
