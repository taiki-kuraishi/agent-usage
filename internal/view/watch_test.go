package view

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

func TestWatchModel(t *testing.T) {
	t.Run("最初の取得の画面が golden と同じで、画面の行の数と、案内の行を除く各行の幅は全ての時刻で同じ", func(t *testing.T) {
		// Arrange
		start, providers, arrivals := scenario()
		var m tea.Model = newWatchModel(func() report.Report { return report.Report{} }, providers, start)
		m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})

		// Act
		frames := play(m, start, arrivals)

		// Assert
		for n, f := range frames {
			lines := strings.Split(f, "\n")
			if len(lines) != 30 {
				t.Errorf("frame %d has %d lines, want 30", n, len(lines))
			}
			for i, line := range lines[:len(lines)-1] {
				if w := ansi.StringWidth(line); w != 80 {
					t.Errorf("frame %d line %d width = %d, want 80", n, i, w)
				}
			}
		}
		golden(t, "watch", frames)
	})

	t.Run("r で取り直した後は、その後に予約した時刻にだけ取り直す", func(t *testing.T) {
		// Arrange
		collects := 0
		var m tea.Model = newWatchModel(func() report.Report { collects++; return report.Report{} }, nil, time.Time{})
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
