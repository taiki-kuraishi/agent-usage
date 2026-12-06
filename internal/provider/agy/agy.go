package agy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

// Orca の antigravity の provider（stablyai/orca の src/main/rate-limits/providers/antigravity）と同じ引数にそろえる。
// --disable-slash-commands を付けると、agy は /usage を課金される prompt として送る。
var usageArgs = []string{"-p", "/usage", "--output-format", "json", "--print-timeout", "20s"}

// agy の changelog によると、1.1.11 より前の版は print mode の /usage で model の turn を使う
var minVersion = [3]int{1, 1, 11}

const billedError = "stopped: agy ran /usage as a billed model turn; check the agy version"

// Provider は agy の CLI の /usage で、agy がログインしているアカウントの quota を読む。
type Provider struct {
	run func(ctx context.Context, args ...string) ([]byte, error)
	// /usage が model の turn を使った後は、--watch で何度も課金しないよう二度と動かさない
	billed *atomic.Bool
}

// New は PATH の agy を自動更新なしで動かす Provider を返す。
func New() Provider {
	return Provider{run: runAgy, billed: &atomic.Bool{}}
}

// agy の自動更新は quota を読む途中で CLI を入れ替えるので止める。1.4.2 は 1 ではなく true だけを受ける
func runAgy(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "agy", args...)
	cmd.Env = append(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	return cmd.Output()
}

type envelope struct {
	Status         string `json:"status"`
	Error          string `json:"error"`
	ConversationID string `json:"conversation_id"`
	NumTurns       int    `json:"num_turns"`
	Command        *struct {
		Name string `json:"name"`
		Data *struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					Window            string   `json:"window"`
					Name              string   `json:"name"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
					Disabled          *bool    `json:"disabled"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

// Layout は agy のログインしている 1 つの account を並べる。
func (p Provider) Layout() usage.Layout {
	return usage.Layout{Service: "agy", Accounts: []string{accountName}}
}

// agy の /usage はアカウントの名前を返さない
const accountName = "signed-in account"

// Fetch は agy の版を確かめてから /usage を動かし、agy の Service を返す。account は 1 つで Service と同時に届くので、done は呼ばない。
// 1. 前の /usage が model の turn を使っていたら、動かさずに返す
// 2. agy が無いか、版が 1.1.11 より古ければ、/usage を動かさずに返す
// 3. /usage の出力から、quota・エラー・model の turn の跡の JSON の行を探す
// 4. quota の行が無く model の turn の跡があれば、以後は動かさない（Orca と同じく、quota を読めた回は止めない）
// 5. agy のエラーの行か、quota の行が無ければ、失敗として返す
// 6. quota の群ごとに、使っている枠を並べる
func (p Provider) Fetch(ctx context.Context, _ func(int, report.Account)) report.Service {
	service := report.Service{Name: "agy"}

	// Step 1: 前の /usage が model の turn を使っていたら、動かさずに返す
	if p.billed.Load() {
		service.Error = billedError
		return service
	}

	// Step 2: agy が無いか、版が 1.1.11 より古ければ、/usage を動かさずに返す
	out, err := p.run(ctx, "--version")
	if errors.Is(err, exec.ErrNotFound) {
		service.Error = "agy not found in PATH"
		return service
	}
	if err != nil {
		service.Error = fmt.Sprintf("agy --version failed: %v", err)
		return service
	}
	version := strings.TrimSpace(string(out))
	if !supported(version) {
		service.Error = fmt.Sprintf("agy %d.%d.%d or newer is needed to read usage without spending quota (found %q)", minVersion[0], minVersion[1], minVersion[2], version)
		return service
	}

	// Step 3: /usage の出力から、quota・エラー・model の turn の跡の JSON の行を探す
	out, runErr := p.run(ctx, usageArgs...)
	var usage, failure *envelope
	var turned bool
	for line := range bytes.Lines(out) {
		var e envelope
		if json.Unmarshal(bytes.TrimSpace(line), &e) != nil {
			continue
		}
		turned = turned || e.NumTurns > 0 || e.ConversationID != ""
		switch {
		case e.Status == "SUCCESS" && e.Command != nil && e.Command.Name == "usage" && e.Command.Data != nil:
			usage = &e
		case e.Status == "ERROR" && e.Error != "":
			failure = &e
		}
	}

	// Step 4: quota の行が無く model の turn の跡があれば、以後は動かさない
	if usage == nil && turned {
		p.billed.Store(true)
		service.Error = billedError
		return service
	}

	// Step 5: agy のエラーの行か、quota の行が無ければ、失敗として返す
	switch {
	case usage == nil && failure != nil:
		service.Error = "agy /usage failed: " + failure.Error
		return service
	case usage == nil && runErr != nil:
		service.Error = fmt.Sprintf("agy /usage failed: %v", runErr)
		return service
	case usage == nil:
		service.Error = "unexpected output from agy /usage: no usage line"
		return service
	}

	// Step 6: quota の群ごとに、使っている枠を並べる
	account := report.Account{Name: accountName}
	for _, g := range usage.Command.Data.Groups {
		for _, b := range g.Buckets {
			// disabled は上限なしの意味で、空きとして描くと尽きた枠の隣に余裕を作ってしまう
			if b.RemainingFraction == nil || (b.Disabled != nil && *b.Disabled) {
				continue
			}
			// agy の response の文（23%）と同じく、fraction の端数（0.22999…）を整数に丸める
			w := report.Window{Name: g.Name + " " + windowName(b.Window, b.Name), UsedPercent: min(100, max(0, math.Round((1-*b.RemainingFraction)*100)))}
			// 使っていない群の reset_time は 1970-01-01 なので、時刻なしにする
			if t, err := time.Parse(time.RFC3339, b.ResetTime); err == nil && t.Unix() > 0 {
				w.ResetsAt = &t
			}
			account.Windows = append(account.Windows, w)
		}
	}
	service.Accounts = []report.Account{account}
	return service
}

// windowName は agy の枠の長さを、ほかのサービスと同じ 5h・weekly の名前にする。知らない長さは agy の名前のまま出す
func windowName(window, name string) string {
	switch window {
	case "5h", "weekly":
		return window
	default:
		return name
	}
}

// supported は agy --version の出力の最初の x.y.z が minVersion 以上かを返す。前後に文字が付いても読めるよう、出力の中から探す
func supported(version string) bool {
	m := versionPattern.FindStringSubmatch(version)
	if m == nil {
		return false
	}
	for i := range minVersion {
		n, _ := strconv.Atoi(m[i+1])
		if n != minVersion[i] {
			return n > minVersion[i]
		}
	}
	return true
}

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)
