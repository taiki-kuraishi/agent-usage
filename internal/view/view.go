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

// Render は Report をサービスごとの固定の幅の枠に入れ、枠ごとの bar と使用率・リセットまでの時間を並べた文字列にする。
func Render(r report.Report) string {
	boxes := make([]string, len(r.Services))
	for i, s := range r.Services {
		boxes[i] = box(s.Name, service(s, r.CheckedAt))
	}
	return lipgloss.JoinVertical(lipgloss.Left, boxes...) + "\n" + footer("checked at "+r.CheckedAt.Format("15:04:05"))
}

// box は title と lines を、幅を超える行を … で切って固定の幅の枠にする。
func box(title string, lines []string) string {
	lines = append([]string{titleStyle.Render(title)}, lines...)
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	return boxStyle.Render(lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n")))
}

// service はサービスの失敗の理由か、account ごとの名前の行と枠の行を返す。
func service(s report.Service, now time.Time) []string {
	var lines []string
	if s.Error != "" {
		lines = append(lines, errorLines(s.Error, 0)...)
	}
	for _, a := range s.Accounts {
		lines = append(lines, account(a, now)...)
	}
	return lines
}

// account は名前の行と、枠ごとの行か失敗の理由を返す。
func account(a report.Account, now time.Time) []string {
	head := nameStyle.Render(a.Name)
	if a.Plan != "" {
		head += mutedStyle.Render(" · " + a.Plan)
	}
	lines := append([]string{head}, errorLines(a.Error, 2)...)
	for _, w := range a.Windows {
		line := fmt.Sprintf("  %s %4.0f%%  %s", bar(w.UsedPercent), w.UsedPercent, w.Name)
		if reset := resetsIn(w.ResetsAt, now); reset != "" {
			line += mutedStyle.Render(" · " + reset)
		}
		lines = append(lines, line)
	}
	return lines
}

// errorLines は text を枠の幅で折り返し、indent だけ字下げした行にする。text が空なら行を返さない。
func errorLines(text string, indent int) []string {
	if text == "" {
		return nil
	}
	var lines []string
	for line := range strings.SplitSeq(lipgloss.Wrap(text, width-indent, ""), "\n") {
		lines = append(lines, errorStyle.PaddingLeft(indent).Render(line))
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
