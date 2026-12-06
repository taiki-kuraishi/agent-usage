package view

import (
	"context"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

type fakeProvider usage.Layout

func (p fakeProvider) Layout() usage.Layout { return usage.Layout(p) }

func (p fakeProvider) Fetch(context.Context) report.Service { return report.Service{Name: p.Service} }

func shape(s string) []int {
	var widths []int
	for line := range strings.SplitSeq(s, "\n") {
		widths = append(widths, ansi.StringWidth(line))
	}
	return widths
}

func TestRender(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	resetsAt := now.Add(2*time.Hour + 30*time.Minute)

	t.Run("失敗したサービスの理由と、ほかのサービスの枠を並べる", func(t *testing.T) {
		// Arrange
		providers := []usage.Provider{
			fakeProvider{Service: "agy", Accounts: []string{"signed-in account"}, Rows: 4},
			fakeProvider{Service: "opencode-go", Accounts: []string{"work"}, Rows: 3},
		}
		r := report.Report{CheckedAt: now, Services: []report.Service{
			{Name: "agy", Error: "agy not found in PATH"},
			{Name: "opencode-go", Accounts: []report.Account{
				{Name: "work", Windows: []report.Window{{Name: "5h", UsedPercent: 25, ResetsAt: &resetsAt}}},
			}},
		}}

		// Act
		lines := strings.Split(ansi.Strip(Render(providers, r)), "\n")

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

	t.Run("枠の数・失敗の長さ・名前の長さによらず、行の数と幅を Layout で決まる形にする", func(t *testing.T) {
		// Arrange
		providers := []usage.Provider{fakeProvider{Service: "claude", Accounts: []string{"/a", "/b"}, Rows: 3}}
		window := report.Window{Name: "5h", UsedPercent: 25, ResetsAt: &resetsAt}
		reports := []report.Report{
			{CheckedAt: now, Services: []report.Service{{Name: "claude", Accounts: []report.Account{
				{Name: "/a", Windows: []report.Window{window}},
				{Name: "/b", Windows: []report.Window{window, window, window}},
			}}}},
			{CheckedAt: now, Services: []report.Service{{Name: "claude", Accounts: []report.Account{
				{Name: strings.Repeat("long-name@example.com ", 5), Plan: "max_5x", Windows: []report.Window{window, window, window, window, window}},
				{Name: "/b", Error: strings.Repeat("not signed in; sign in with au account add claude <NAME>. ", 6)},
			}}}},
			{CheckedAt: now, Services: []report.Service{{Name: "claude", Error: "no signed-in claude config dir found"}}},
		}

		// Act
		var shapes [][]int
		for _, r := range reports {
			shapes = append(shapes, shape(Render(providers, r)))
		}

		// Assert
		for i, s := range shapes[1:] {
			if !slices.Equal(s, shapes[0]) {
				t.Errorf("line widths of report %d = %v, want %v", i+1, s, shapes[0])
			}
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
