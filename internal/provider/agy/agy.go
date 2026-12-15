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
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

// Orca と同じ -p /usage は、login が切れていると browser の OAuth を始めて待つ。usage の subcommand は sign in を促す文を出して終わる
var usageArgs = []string{"usage", "--json"}

var statusArgs = []string{"login", "--status"}

// login --status は 1.5.28 で入った
var minVersion = [3]int{1, 5, 28}

// Provider は agy の CLI の usage で、agy がログインしているアカウントの quota を読む。
type Provider struct {
	// dirs は account の HOME。先頭は agy の既定のログインで、空なら HOME を変えない
	dirs []string
	// run は dir の HOME で agy を動かす
	run func(ctx context.Context, dir string, args ...string) ([]byte, error)
}

// New は agy の既定のログインと、extra の dir の account を読む Provider を返す。
// 1. 既定のログインを先頭に置く
// 2. extra を Clean し、重複を除いて並べる
func New(extra []string) Provider {
	// Step 1: 既定のログインを先頭に置く
	dirs := []string{""}

	// Step 2: extra を Clean し、重複を除いて並べる
	for _, d := range extra {
		if d = filepath.Clean(d); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return Provider{dirs: dirs, run: runAgy}
}

// Command は dir のアカウントの agy を返す。dir が空なら本来の HOME のログインで動かす。
// 1. 自動更新を止める
// 2. dir があれば、HOME を dir にし、token を Keychain ではなく dir の file に置き、ADC のログインを外す
// 3. 環境から同じ名前を消してから、au の値を足す
func Command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	// Step 1: 自動更新を止める
	// agy の自動更新は quota を読む途中で CLI を入れ替えるので止める。1.4.2 は 1 ではなく true だけを受ける
	drop := []string{"AGY_CLI_DISABLE_AUTO_UPDATE"}
	set := []string{"AGY_CLI_DISABLE_AUTO_UPDATE=true"}

	// Step 2: dir があれば、HOME を dir にし、token を Keychain ではなく dir の file に置き、ADC のログインを外す
	// macOS では token の Keychain の枠が 1 つなので、file に置かないと dir 同士が同じ token を取り合う。AGY_ADC_AUTH は dir のログインより優先される
	if dir != "" {
		drop = append(drop, "HOME", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "AGY_ADC_AUTH")
		set = append(set, "HOME="+dir, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=true")
	}

	// Step 3: 環境から同じ名前を消してから、au の値を足す
	// agy は環境変数が重複すると先頭の値を読む
	cmd := exec.CommandContext(ctx, "agy", args...)
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(drop, name)
	}), set...)
	return cmd
}

// runAgy は dir の HOME で agy を動かし、stdout を返す。
func runAgy(ctx context.Context, dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return Command(ctx, dir, args...).Output()
}

type envelope struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Command *struct {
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

// accountName は dir の account の、取得の前に出す名前を返す。dir が空なら agy の既定のログイン
func accountName(dir string) string {
	if dir == "" {
		return "signed-in account"
	}
	return dir
}

// Layout は既定のログインと登録した dir の account を並べる。取得の後に login --status の email が分かれば email に変わる
func (p Provider) Layout() usage.Layout {
	accounts := make([]string, len(p.dirs))
	for i, dir := range p.dirs {
		accounts[i] = accountName(dir)
	}
	return usage.Layout{Service: "agy", Accounts: accounts}
}

// Fetch は agy の版を確かめてから account ごとに agy を並行に動かし、取れた account から done に渡して、agy の Service を返す。
// 1. agy が無いか、usage の subcommand が無い古い版なら、usage を動かさずに返す
// 2. account ごとに login --status と usage を動かし、取れた account から done に渡す
func (p Provider) Fetch(ctx context.Context, done func(int, report.Account)) report.Service {
	service := report.Service{Name: "agy"}

	// Step 1: agy が無いか、usage の subcommand が無い古い版なら、usage を動かさずに返す
	out, err := p.run(ctx, "", "--version")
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

	// Step 2: account ごとに login --status と usage を動かし、取れた account から done に渡す
	accounts := make([]report.Account, len(p.dirs))
	var wg sync.WaitGroup
	for i, dir := range p.dirs {
		wg.Go(func() { accounts[i] = p.account(ctx, dir); done(i, accounts[i]) })
	}
	wg.Wait()
	service.Accounts = accounts
	return service
}

// account は 1 つの dir で agy login --status と usage を動かし、枠か、表示する失敗の文を返す。
// 1. login --status が exit code 1 で終わったら未ログインの文を、それ以外の失敗なら動かせなかった理由を返す
// 2. stdout の email を account の名前にする
// 3. usage の出力から、quota とエラーの JSON の行を探す
// 4. agy のエラーの行か、quota の行が無ければ、失敗として返す
// 5. quota の群ごとに、使っている枠を並べる
func (p Provider) account(ctx context.Context, dir string) report.Account {
	account := report.Account{Name: accountName(dir)}

	// Step 1: login --status が exit code 1 で終わったら未ログインの文を、それ以外の失敗なら動かせなかった理由を返す
	out, err := p.run(ctx, dir, statusArgs...)
	if err != nil {
		var exit *exec.ExitError
		switch {
		case !errors.As(err, &exit) || exit.ExitCode() != 1:
			account.Error = "agy login --status failed: " + reason(err)
		case dir == "":
			account.Error = "not signed in; run agy to sign in"
		default:
			account.Error = fmt.Sprintf("not signed in; sign in again with au account add agy %s", filepath.Base(dir))
		}
		return account
	}

	// Step 2: stdout の email を account の名前にする
	if email := signedInAs(string(out)); email != "" {
		account.Name = email
	}

	// Step 3: usage の出力から、quota とエラーの JSON の行を探す
	out, runErr := p.run(ctx, dir, usageArgs...)
	var usage, failure *envelope
	for line := range bytes.Lines(out) {
		var e envelope
		if json.Unmarshal(bytes.TrimSpace(line), &e) != nil {
			continue
		}
		switch {
		case e.Status == "SUCCESS" && e.Command != nil && e.Command.Name == "usage" && e.Command.Data != nil:
			usage = &e
		case e.Status == "ERROR" && e.Error != "":
			failure = &e
		}
	}

	// Step 4: agy のエラーの行か、quota の行が無ければ、失敗として返す
	switch {
	case usage == nil && failure != nil:
		account.Error = "agy usage failed: " + failure.Error
		return account
	case usage == nil && runErr != nil:
		account.Error = "agy usage failed: " + reason(runErr)
		return account
	case usage == nil:
		account.Error = "unexpected output from agy usage: no usage line"
		return account
	}

	// Step 5: quota の群ごとに、使っている枠を並べる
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
	return account
}

// signedInAs は agy login --status の出力（Signed in as <email> (Google OAuth).）から email を返す。読めなければ空を返す
func signedInAs(out string) string {
	_, rest, ok := strings.Cut(out, "Signed in as ")
	if !ok {
		return ""
	}
	email, _, _ := strings.Cut(rest, " (")
	return strings.TrimSpace(email)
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
