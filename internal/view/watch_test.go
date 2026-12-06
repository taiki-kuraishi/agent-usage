package view

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

func TestWatchModel(t *testing.T) {
	t.Run("r で取り直した後は、その後に予約した時刻にだけ取り直す", func(t *testing.T) {
		// Arrange
		collects := 0
		var m tea.Model = newWatchModel(func() report.Report { collects++; return report.Report{} }, nil)
		m, _ = m.Update(reportMsg{})
		m, _ = m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
		m, _ = m.Update(reportMsg{})
		collects = 0

		// Act
		for _, tick := range []tickMsg{{gen: 1}, {gen: 2}} {
			var cmd tea.Cmd
			if m, cmd = m.Update(tick); cmd != nil {
				m, _ = m.Update(cmd())
			}
		}

		// Assert
		if collects != 1 {
			t.Errorf("collects = %d, want 1", collects)
		}
	})
}
