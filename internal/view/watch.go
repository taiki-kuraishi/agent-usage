package view

import (
	"errors"
	"fmt"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

// RefreshInterval は対話の表示で usage を取り直す間隔。
const RefreshInterval = 30 * time.Second

type reportMsg report.Report

// gen が watchModel の gen と違う tickMsg は、r で取り直す前に予約した古い取り直し。
type tickMsg struct{ gen int }

type watchModel struct {
	collect    func() report.Report
	providers  []usage.Provider
	viewport   viewport.Model
	refreshing bool
	gen        int
}

// Watch は Render と同じ表示を画面に出したまま、RefreshInterval ごとと r キーで取り直し、q か Ctrl+C で終わる。
func Watch(collect func() report.Report, providers []usage.Provider) error {
	_, err := tea.NewProgram(newWatchModel(collect, providers)).Run()
	// raw mode の外から届いた SIGINT も、Ctrl+C のキーと同じく正常な終わりにする
	if errors.Is(err, tea.ErrInterrupted) {
		return nil
	}
	return err
}

func newWatchModel(collect func() report.Report, providers []usage.Provider) watchModel {
	m := watchModel{collect: collect, providers: providers, viewport: viewport.New(), refreshing: true}
	m.viewport.SetHorizontalStep(8)
	m.viewport.SetContent("loading usage…")
	return m
}

// Init は最初の取得を始める。
func (m watchModel) Init() tea.Cmd {
	return m.fetch()
}

// fetch は usage を取り、結果を reportMsg として返す command を作る。
func (m watchModel) fetch() tea.Cmd {
	return func() tea.Msg { return reportMsg(m.collect()) }
}

// Update は取得の結果・予約した取り直し・キーの操作・端末の大きさを受ける。
// 1. 取得が終わったら表示を差し替え、次の取り直しを予約する
// 2. 最新の予約の時刻になったら取り直す
// 3. q と Ctrl+C は終わり、r は取得中でなければすぐ取り直す
// 4. 端末の大きさが変わったら、操作の案内の 1 行を除いた高さに表示を合わせる
// 5. それ以外のキーは、画面に収まらない表示のスクロールに使う
func (m watchModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	// Step 1: 取得が終わったら表示を差し替え、次の取り直しを予約する
	case reportMsg:
		m.viewport.SetContent(Render(m.providers, report.Report(msg)))
		m.refreshing = false
		m.gen++
		gen := m.gen
		return m, tea.Tick(RefreshInterval, func(time.Time) tea.Msg { return tickMsg{gen} })
	// Step 2: 最新の予約の時刻になったら取り直す
	case tickMsg:
		if msg.gen != m.gen || m.refreshing {
			return m, nil
		}
		m.refreshing = true
		return m, m.fetch()
	// Step 3: q と Ctrl+C は終わり、r は取得中でなければすぐ取り直す
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "r":
			if m.refreshing {
				return m, nil
			}
			m.refreshing = true
			return m, m.fetch()
		}
	// Step 4: 端末の大きさが変わったら、操作の案内の 1 行を除いた高さに表示を合わせる
	case tea.WindowSizeMsg:
		m.viewport.SetWidth(msg.Width)
		m.viewport.SetHeight(msg.Height - 1)
		return m, nil
	}

	// Step 5: それ以外のキーは、画面に収まらない表示のスクロールに使う
	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	return m, cmd
}

// View は表示の下に操作の案内を 1 行足す。
// 1. 取得中は、取り直しの案内の代わりに取得中と出す
func (m watchModel) View() tea.View {
	status := fmt.Sprintf("refreshes every %s · r refresh · arrows scroll · q quit", RefreshInterval)
	// Step 1: 取得中は、取り直しの案内の代わりに取得中と出す
	if m.refreshing {
		status = "refreshing… · arrows scroll · q quit"
	}
	v := tea.NewView(m.viewport.View() + "\n" + mutedStyle.Render(status))
	v.AltScreen = true
	return v
}
