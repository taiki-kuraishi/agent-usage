package view

import (
	"slices"
	"strings"
	"testing"
	"time"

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
				{Name: "work", Windows: []usage.Window{{Name: "5h", UsedPercent: 30, ResetsAt: &resetsAt}}},
			}},
		}}

		// Act
		lines := strings.Split(ansi.Strip(Render(report)), "\n")

		// Assert
		var got []string
		for _, line := range lines {
			got = append(got, strings.Join(strings.Fields(strings.Trim(line, "│ ")), " "))
		}
		bar := strings.Repeat("█", 7) + strings.Repeat("░", 17)
		want := []string{"claude", "orca account list failed: Orca is not running", "opencode-go", "work", "5h " + bar + " 30% resets in 2h30m"}
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("Render() has no line %q in\n%s", w, strings.Join(got, "\n"))
			}
		}
	})
}
