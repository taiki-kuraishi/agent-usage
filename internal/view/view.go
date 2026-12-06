package view

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"charm.land/bubbles/v2/progress"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

const (
	barWidth = 16
	// 取得の前後で枠の幅が変わらないよう、中身ではなく固定の幅にする。agy の最も長い枠の名前（Claude and GPT models weekly）と resets in 23h59m が 1 行に入る
	width    = 73
	boxWidth = width + 4
)

var (
	boxStyle   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.BrightBlack).Padding(0, 1)
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Cyan)
	nameStyle  = lipgloss.NewStyle().Bold(true)
	mutedStyle = lipgloss.NewStyle().Foreground(lipgloss.BrightBlack)
	errorStyle = lipgloss.NewStyle().Foreground(lipgloss.Red)
)

// Render は Report を providers の Layout の行数と固定の幅に入れ、サービスごとの枠に、枠ごとの bar と使用率・リセットまでの時間を並べた文字列にする。
func Render(providers []usage.Provider, r report.Report) string {
	boxes := make([]string, len(providers))
	for i, p := range providers {
		boxes[i] = box(p.Layout(), r.Services[i], r.CheckedAt)
	}
	return lipgloss.JoinVertical(lipgloss.Left, boxes...) + "\n" + footer("checked at "+r.CheckedAt.Format("15:04:05"))
}

// box は 1 つのサービスを、Layout で決まる行数の枠にする。
// 1. サービスごと失敗していれば、account の行の分まで理由を並べる
// 2. それ以外は account ごとに、名前の行と Rows 行の枠を並べる
func box(l usage.Layout, s report.Service, now time.Time) string {
	lines := []string{titleStyle.Render(l.Service)}
	// Step 1: サービスごと失敗していれば、account の行の分まで理由を並べる
	if s.Error != "" {
		height := l.Rows
		if len(l.Accounts) > 0 {
			height = len(l.Accounts) * (1 + l.Rows)
		}
		lines = append(lines, errorLines(s.Error, 0, height)...)
	} else {
		// Step 2: それ以外は account ごとに、名前の行と Rows 行の枠を並べる
		for _, a := range s.Accounts {
			lines = append(lines, account(a, l.Rows, now)...)
		}
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	return boxStyle.Render(lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n")))
}

// account は名前の行と、rows 行ちょうどの枠か失敗の理由を返す。
// 1. 失敗していれば、理由を rows 行に折り返す
// 2. 枠が rows より多ければ、最後の行を残りの数にする
// 3. 枠が rows より少なければ、空の行で埋める
func account(a report.Account, rows int, now time.Time) []string {
	head := nameStyle.Render(a.Name)
	if a.Plan != "" {
		head += mutedStyle.Render(" · " + a.Plan)
	}
	// Step 1: 失敗していれば、理由を rows 行に折り返す
	if a.Error != "" {
		return append([]string{head}, errorLines(a.Error, 2, rows)...)
	}

	// Step 2: 枠が rows より多ければ、最後の行を残りの数にする
	windows := a.Windows
	var more string
	if len(windows) > rows {
		windows = windows[:rows-1]
		more = mutedStyle.Render(fmt.Sprintf("  +%d more", len(a.Windows)-len(windows)))
	}
	lines := []string{head}
	for _, w := range windows {
		line := fmt.Sprintf("  %s %4.0f%%  %s", bar(w.UsedPercent), w.UsedPercent, w.Name)
		if reset := resetsIn(w.ResetsAt, now); reset != "" {
			line += mutedStyle.Render(" · " + reset)
		}
		lines = append(lines, line)
	}
	if more != "" {
		lines = append(lines, more)
	}

	// Step 3: 枠が rows より少なければ、空の行で埋める
	for len(lines) < 1+rows {
		lines = append(lines, "")
	}
	return lines
}

// errorLines は text を枠の幅で折り返し、ちょうど n 行にする。入りきらなければ最後の行を … で切る。
func errorLines(text string, indent, n int) []string {
	wrapped := strings.Split(lipgloss.Wrap(text, width-indent, ""), "\n")
	if len(wrapped) > n {
		wrapped[n-1] = ansi.Truncate(wrapped[n-1]+" …", width-indent, "…")
		wrapped = wrapped[:n]
	}
	lines := make([]string, n)
	for i := range lines {
		if i < len(wrapped) {
			lines[i] = errorStyle.PaddingLeft(indent).Render(wrapped[i])
		}
	}
	return lines
}

// footer は枠の下の 1 行を、枠と同じ幅にそろえる。
func footer(text string) string {
	return lipgloss.NewStyle().Width(boxWidth).Render(mutedStyle.Render(text))
}

func barColor(percent float64) color.Color {
	switch {
	case percent >= 80:
		return lipgloss.Red
	case percent >= 50:
		return lipgloss.Yellow
	default:
		return lipgloss.Green
	}
}

func bar(percent float64) string {
	return progress.New(progress.WithWidth(barWidth), progress.WithoutPercentage(), progress.WithFillCharacters('█', '░'), progress.WithColors(barColor(percent))).ViewAs(percent / 100)
}

func resetsIn(at *time.Time, now time.Time) string {
	if at == nil {
		return ""
	}
	d := at.Sub(now)
	switch {
	case d <= 0:
		return "resetting"
	case d >= 24*time.Hour:
		return fmt.Sprintf("resets in %dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	case d >= time.Hour:
		return fmt.Sprintf("resets in %dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	case d >= time.Minute:
		return fmt.Sprintf("resets in %dm", int(d.Minutes()))
	default:
		return "resets in <1m"
	}
}
