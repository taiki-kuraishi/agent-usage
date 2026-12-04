package usage

import (
	"context"
	"sync"
	"time"
)

// Window は 1 つの枠の使用率とリセットの時刻。
type Window struct {
	Name        string     `json:"name"`
	UsedPercent float64    `json:"usedPercent"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
}

// Account は 1 つのアカウントか key の枠か、取れなかった理由。
type Account struct {
	Name    string   `json:"name"`
	Current bool     `json:"current,omitempty"`
	Plan    string   `json:"plan,omitempty"`
	Windows []Window `json:"windows,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// Service は 1 つのサービスのアカウントの一覧か、取り元ごと失敗した理由。
type Service struct {
	Name     string    `json:"name"`
	Accounts []Account `json:"accounts,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// Report は 1 回の取得でそろえた全サービスの usage。
type Report struct {
	CheckedAt time.Time `json:"checkedAt"`
	Services  []Service `json:"services"`
}

// Collect は Orca と OpenCode Go の取り元を並行に読み、claude・codex・agy・opencode-go の順の Report を返す。
func Collect(ctx context.Context, keys []Key) Report {
	var orca []Service
	var openCode Service
	var wg sync.WaitGroup
	wg.Go(func() { orca = orcaServices(ctx) })
	wg.Go(func() { openCode = openCodeGo(ctx, openCodeGoURL, keys) })
	wg.Wait()
	return Report{CheckedAt: time.Now(), Services: append(orca, openCode)}
}

// unixMilli は orca のミリ秒の時刻を time にし、0 以下（agy が使っていない群に返す 0）は時刻なしにする。
func unixMilli(ms int64) *time.Time {
	if ms <= 0 {
		return nil
	}
	t := time.UnixMilli(ms)
	return &t
}
