package view

import (
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

func TestRender(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	resetsAt := now.Add(2*time.Hour + 30*time.Minute)

	t.Run("失敗したサービスの理由と、ほかのサービスの枠を並べる", func(t *testing.T) {
		// Arrange
		r := report.Report{CheckedAt: now, Services: []report.Service{
			{Name: "agy", Error: "agy not found in PATH"},
			{Name: "opencode-go", Accounts: []report.Account{
				{Name: "work", Windows: []report.Window{{Name: "5h", UsedPercent: 25, ResetsAt: &resetsAt}}},
			}},
		}}

		// Act
		lines := strings.Split(ansi.Strip(Render(r)), "\n")

		// Assert
		var got []string
		for _, line := range lines {
			got = append(got, strings.Join(strings.Fields(strings.Trim(line, "│ ")), " "))
		}
		bar := strings.Repeat("█", 4) + strings.Repeat("░", 12)
		want := []string{"agy", "agy not found in PATH", "opencode-go", "work", bar + " 25% 5h · resets in 2h30m"}
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("Render() has no line %q in\n%s", w, strings.Join(got, "\n"))
			}
		}
	})

	t.Run("名前・枠の名前・失敗の理由の長さによらず、全ての行を同じ幅にし、bar を同じ列に置く", func(t *testing.T) {
		// Arrange
		r := report.Report{CheckedAt: now, Services: []report.Service{
			{Name: "claude", Accounts: []report.Account{
				{Name: strings.Repeat("long-name@example.com ", 5), Plan: "max_5x", Windows: []report.Window{
					{Name: "5h", UsedPercent: 25, ResetsAt: &resetsAt},
					{Name: "Claude and GPT models weekly", UsedPercent: 100, ResetsAt: &resetsAt},
				}},
				{Name: "/b", Error: strings.Repeat("not signed in; sign in with au account add claude <NAME>. ", 3)},
			}},
			{Name: "codex", Error: "no signed-in codex home found"},
		}}

		// Act
		lines := strings.Split(Render(r), "\n")

		// Assert
		var widths, bars []int
		for _, line := range lines {
			widths = append(widths, ansi.StringWidth(line))
			if plain := ansi.Strip(line); strings.ContainsAny(plain, "█░") {
				bars = append(bars, strings.IndexAny(plain, "█░"))
			}
		}
		if slices.Min(widths) != boxWidth || slices.Max(widths) != boxWidth {
			t.Errorf("line widths = %v, want all %d", widths, boxWidth)
		}
		if len(bars) != 2 || bars[0] != bars[1] {
			t.Errorf("bar columns = %v, want 2 equal columns", bars)
		}
	})
}

func TestBarColor(t *testing.T) {
	t.Run("50% 以上を黄、80% 以上を赤にする", func(t *testing.T) {
		// Arrange
		percents := []float64{49, 50, 79, 80}

		// Act
		var got []color.Color
		for _, p := range percents {
			got = append(got, barColor(p))
		}

		// Assert
		want := []color.Color{lipgloss.Green, lipgloss.Yellow, lipgloss.Yellow, lipgloss.Red}
		if !slices.Equal(got, want) {
			t.Errorf("barColor(%v) = %v, want %v", percents, got, want)
		}
	})
}
