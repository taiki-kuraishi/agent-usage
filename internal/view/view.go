package view

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"charm.land/bubbles/v2/progress"
	"charm.land/lipgloss/v2"

	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

const (
	barWidth   = 16
	errorWidth = 72
)

var (
	boxStyle   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.BrightBlack).Padding(0, 1)
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Cyan)
	nameStyle  = lipgloss.NewStyle().Bold(true)
	mutedStyle = lipgloss.NewStyle().Foreground(lipgloss.BrightBlack)
	errorStyle = lipgloss.NewStyle().Foreground(lipgloss.Red)
)

// Render は Report をサービスごとの枠に入れ、枠ごとの bar と使用率・リセットまでの時間を並べた文字列にする。
func Render(r usage.Report) string {
	labelWidth := 0
	for _, s := range r.Services {
		for _, a := range s.Accounts {
			for _, w := range a.Windows {
				labelWidth = max(labelWidth, lipgloss.Width(w.Name))
			}
		}
	}
	contents := make([]string, len(r.Services))
	contentWidth := 0
	for i, s := range r.Services {
		contents[i] = service(s, labelWidth, r.CheckedAt)
		contentWidth = max(contentWidth, lipgloss.Width(contents[i]))
	}
	boxes := make([]string, len(contents))
	for i, c := range contents {
		boxes[i] = boxStyle.Render(lipgloss.NewStyle().Width(contentWidth).Render(c))
	}
	return lipgloss.JoinVertical(lipgloss.Left, boxes...) + "\n" + mutedStyle.Render("checked at "+r.CheckedAt.Format("15:04:05"))
}

func service(s usage.Service, labelWidth int, now time.Time) string {
	lines := []string{titleStyle.Render(s.Name)}
	if s.Error != "" {
		lines = append(lines, errorText(s.Error, 0))
	}
	for _, a := range s.Accounts {
		head := nameStyle.Render(a.Name)
		if a.Plan != "" {
			head += mutedStyle.Render(" · " + a.Plan)
		}
		if a.Current {
			head += mutedStyle.Render(" · current")
		}
		lines = append(lines, head)
		if a.Error != "" {
			lines = append(lines, errorText(a.Error, 2))
		}
		for _, w := range a.Windows {
			lines = append(lines, fmt.Sprintf("  %-*s %s %4.0f%%  %s", labelWidth, w.Name, bar(w.UsedPercent), w.UsedPercent, mutedStyle.Render(resetsIn(w.ResetsAt, now))))
		}
	}
	return strings.Join(lines, "\n")
}

func errorText(text string, indent int) string {
	return errorStyle.PaddingLeft(indent).Render(lipgloss.Wrap(text, errorWidth, ""))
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
