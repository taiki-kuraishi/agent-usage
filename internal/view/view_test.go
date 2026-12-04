package view

import (
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

func TestRender(t *testing.T) {
	t.Run("失敗したサービスの理由と、ほかのサービスの枠を並べる", func(t *testing.T) {
		// Arrange
		now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
		resetsAt := now.Add(2*time.Hour + 30*time.Minute)
		report := usage.Report{CheckedAt: now, Services: []usage.Service{
			{Name: "claude", Error: "orca account list failed: Orca is not running"},
			{Name: "opencode-go", Accounts: []usage.Account{
				{Name: "work", Windows: []usage.Window{{Name: "5h", UsedPercent: 25, ResetsAt: &resetsAt}}},
			}},
		}}

		// Act
		lines := strings.Split(ansi.Strip(Render(report)), "\n")

		// Assert
		var got []string
		for _, line := range lines {
			got = append(got, strings.Join(strings.Fields(strings.Trim(line, "│ ")), " "))
		}
		bar := strings.Repeat("█", 4) + strings.Repeat("░", 12)
		want := []string{"claude", "orca account list failed: Orca is not running", "opencode-go", "work", "5h " + bar + " 25% resets in 2h30m"}
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("Render() has no line %q in\n%s", w, strings.Join(got, "\n"))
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
