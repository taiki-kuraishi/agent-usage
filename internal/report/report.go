package report

import "time"

// Window は 1 つの枠の使用率とリセットの時刻。
type Window struct {
	Name        string     `json:"name"`
	UsedPercent float64    `json:"usedPercent"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
}

// Account は 1 つのアカウントか key の枠か、取れなかった理由。
type Account struct {
	Name    string   `json:"name"`
	Plan    string   `json:"plan,omitempty"`
	Windows []Window `json:"windows,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// Service は 1 つのサービスのアカウントの一覧か、サービスごと失敗した理由。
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
