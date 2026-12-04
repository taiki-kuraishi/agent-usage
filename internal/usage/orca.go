package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const orcaTimeout = 30 * time.Second

type orcaWindow struct {
	Name        string   `json:"name"`
	UsedPercent *float64 `json:"usedPercent"`
	ResetsAt    int64    `json:"resetsAt"`
}

type orcaLimits struct {
	Status      string        `json:"status"`
	Error       string        `json:"error"`
	PlanType    string        `json:"planType"`
	Session     *orcaWindow   `json:"session"`
	Weekly      *orcaWindow   `json:"weekly"`
	FableWeekly *orcaWindow   `json:"fableWeekly"`
	Buckets     []*orcaWindow `json:"buckets"`
}

type orcaInactive struct {
	AccountID  string      `json:"accountId"`
	RateLimits *orcaLimits `json:"rateLimits"`
	IsFetching bool        `json:"isFetching"`
}

type orcaAccounts struct {
	ActiveAccountID string `json:"activeAccountId"`
	Accounts        []struct {
		ID    string `json:"id"`
		Email string `json:"email"`
	} `json:"accounts"`
}

type orcaOutput struct {
	OK    bool `json:"ok"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Result *struct {
		Claude      *orcaAccounts `json:"claude"`
		Codex       *orcaAccounts `json:"codex"`
		Antigravity *struct {
			CurrentAccount *struct {
				Email string `json:"email"`
			} `json:"currentAccount"`
		} `json:"antigravity"`
		RateLimits *struct {
			Claude                 *orcaLimits    `json:"claude"`
			InactiveClaudeAccounts []orcaInactive `json:"inactiveClaudeAccounts"`
			Codex                  *orcaLimits    `json:"codex"`
			InactiveCodexAccounts  []orcaInactive `json:"inactiveCodexAccounts"`
			Antigravity            *orcaLimits    `json:"antigravity"`
		} `json:"rateLimits"`
	} `json:"result"`
}

var orcaServiceNames = []string{"claude", "codex", "agy"}

// orcaServices は orca account list --json を 1 回呼び、claude・codex・agy の Service を返す。
func orcaServices(ctx context.Context) []Service {
	ctx, cancel := context.WithTimeout(ctx, orcaTimeout)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "orca", "account", "list", "--json")
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return orcaFailed(fmt.Sprintf("orca account list --json failed: %v %s", err, strings.TrimSpace(stderr.String())))
	}
	return parseOrca(out)
}

// parseOrca は orca account list --json の出力を claude・codex・agy の Service に読み替える。
// rateLimits は orca の help に無い出力なので、要る項目が欠けたら形が変わったと分かる文を返す。
// 1. JSON として読めなければ、3 つとも読めなかった理由を返す
// 2. orca が失敗を返したら、3 つともその文を返す
// 3. result.rateLimits が無ければ、3 つとも形が変わったと返す
// 4. サービスごとに、今のアカウントとそれ以外のアカウントを並べる
func parseOrca(data []byte) []Service {
	// Step 1: JSON として読めなければ、3 つとも読めなかった理由を返す
	var out orcaOutput
	if err := json.Unmarshal(data, &out); err != nil {
		return orcaFailed(fmt.Sprintf("cannot decode orca account list --json (format may have changed): %v", err))
	}

	// Step 2: orca が失敗を返したら、3 つともその文を返す
	if !out.OK {
		message := "unknown error"
		if out.Error != nil {
			message = out.Error.Message
		}
		return orcaFailed("orca account list failed: " + message)
	}

	// Step 3: result.rateLimits が無ければ、3 つとも形が変わったと返す
	if out.Result == nil || out.Result.RateLimits == nil {
		return orcaFailed(missing("result.rateLimits"))
	}

	// Step 4: サービスごとに、今のアカウントとそれ以外のアカウントを並べる
	limits := out.Result.RateLimits
	agyName := "current login"
	if agy := out.Result.Antigravity; agy != nil && agy.CurrentAccount != nil && agy.CurrentAccount.Email != "" {
		agyName = agy.CurrentAccount.Email
	}
	return []Service{
		managedService("claude", out.Result.Claude, limits.Claude, limits.InactiveClaudeAccounts),
		managedService("codex", out.Result.Codex, limits.Codex, limits.InactiveCodexAccounts),
		singleService("agy", agyName, limits.Antigravity),
	}
}

func managedService(name string, accounts *orcaAccounts, current *orcaLimits, inactive []orcaInactive) Service {
	if current == nil {
		return Service{Name: name, Error: missing("result.rateLimits." + name)}
	}
	label := func(id string) string {
		if accounts != nil {
			for _, a := range accounts.Accounts {
				if a.ID == id && a.Email != "" {
					return a.Email
				}
			}
		}
		if id == "" || strings.HasSuffix(id, "-system-default") {
			return "system"
		}
		return id
	}
	activeID := ""
	if accounts != nil {
		activeID = accounts.ActiveAccountID
	}
	first := account(label(activeID), current)
	first.Current = true
	service := Service{Name: name, Accounts: []Account{first}}
	for _, a := range inactive {
		switch {
		case a.RateLimits != nil:
			service.Accounts = append(service.Accounts, account(label(a.AccountID), a.RateLimits))
		case a.IsFetching:
			service.Accounts = append(service.Accounts, Account{Name: label(a.AccountID), Error: "orca is still fetching the usage of this account"})
		default:
			service.Accounts = append(service.Accounts, Account{Name: label(a.AccountID), Error: missing("rateLimits of " + a.AccountID)})
		}
	}
	return service
}

func singleService(name, accountName string, limits *orcaLimits) Service {
	if limits == nil {
		return Service{Name: name, Error: missing("result.rateLimits.antigravity")}
	}
	return Service{Name: name, Accounts: []Account{account(accountName, limits)}}
}

// account は 1 つのアカウントの rateLimits を枠の一覧か、取れなかった理由に読み替える。
// 1. status が ok でなければ、orca の文を理由にする
// 2. 枠を並べ、usedPercent の無い枠があれば形が変わったと返す
// 3. 枠が 1 つも無ければ、形が変わったと返す
func account(name string, l *orcaLimits) Account {
	a := Account{Name: name, Plan: l.PlanType}

	// Step 1: status が ok でなければ、orca の文を理由にする
	if l.Status != "ok" {
		a.Error = l.Error
		if a.Error == "" {
			a.Error = "status " + l.Status
		}
		return a
	}

	// Step 2: 枠を並べ、usedPercent の無い枠があれば形が変わったと返す
	windows := l.Buckets
	// agy の buckets は session・weekly をモデルの群ごとに分けたもので、session・weekly と重なる
	if len(windows) == 0 {
		windows = []*orcaWindow{named(l.Session, "5h"), named(l.Weekly, "weekly"), named(l.FableWeekly, "fable weekly")}
	}
	for _, w := range windows {
		if w == nil {
			continue
		}
		if w.UsedPercent == nil {
			a.Error = missing("usedPercent of " + w.Name)
			return a
		}
		a.Windows = append(a.Windows, Window{Name: w.Name, UsedPercent: *w.UsedPercent, ResetsAt: unixMilli(w.ResetsAt)})
	}

	// Step 3: 枠が 1 つも無ければ、形が変わったと返す
	if len(a.Windows) == 0 {
		a.Error = missing("usage windows")
	}
	return a
}

func orcaFailed(reason string) []Service {
	services := make([]Service, len(orcaServiceNames))
	for i, name := range orcaServiceNames {
		services[i] = Service{Name: name, Error: reason}
	}
	return services
}

func named(w *orcaWindow, name string) *orcaWindow {
	if w != nil {
		w.Name = name
	}
	return w
}

func missing(field string) string {
	return "orca account list --json has no " + field + " (format may have changed)"
}
