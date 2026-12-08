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

// Orca と同じ -p /usage は、login が切れていると browser の OAuth を始めて待つ。usage の subcommand は sign in を促す文を出して終わる
var usageArgs = []string{"usage", "--json"}

var minVersion = [3]int{1, 5, 22}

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

// agy の自動更新は quota を読む途中で CLI を入れ替えるので止める。1.4.2 は 1 ではなく true だけを受ける。
// agy は stdin が端末か /dev/null だと、login が切れたときに browser を開いて待つので、空の pipe を渡す
func runAgy(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "agy", args...)
	cmd.Env = append(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	cmd.Stdin = strings.NewReader("")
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

// Layout は agy を、account の名前を出さずに並べる。agy の /usage はアカウントの名前を返さず、失敗するとサービスの理由の 1 行になる
func (p Provider) Layout() usage.Layout {
	return usage.Layout{Service: "agy"}
}

// Fetch は agy の版を確かめてから /usage を動かし、agy の Service を返す。account は Service と同時にしか分からないので、done は呼ばない。
// 1. 前の /usage が model の turn を使っていたら、動かさずに返す
// 2. agy が無いか、usage の subcommand が無い古い版なら、usage を動かさずに返す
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

	// Step 2: agy が無いか、usage の subcommand が無い古い版なら、usage を動かさずに返す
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
		service.Error = fmt.Sprintf("agy %d.%d.%d or newer is needed to read usage (found %q)", minVersion[0], minVersion[1], minVersion[2], version)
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
		service.Error = "agy usage failed: " + failure.Error
		return service
	case usage == nil && runErr != nil:
		service.Error = "agy usage failed: " + reason(runErr)
		return service
	case usage == nil:
		service.Error = "unexpected output from agy usage: no usage line"
		return service
	}

	// Step 6: quota の群ごとに、使っている枠を並べる
	account := report.Account{Name: "signed-in account"}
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

// reason は agy が失敗した理由を返す。agy は sign in を促す文などを stderr の Error: の行に書き、無ければ終了の状態を返す
func reason(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		for line := range bytes.Lines(exit.Stderr) {
			if message, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("Error: ")); ok {
				return string(message)
			}
		}
	}
	return err.Error()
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
