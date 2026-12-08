package view

import (
	"context"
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
	// 最初の取得の途中の表示は、そろった report からは作れないので、取得中の account を持つ showModel を使う
	first      showModel
	collect    func() report.Report
	viewport   viewport.Model
	refreshing bool
	gen        int
}

// Watch は枠と account の行を先に出して取れたものから埋め、その後は RefreshInterval ごとと r キーで取り直し、q か Ctrl+C で終わる。
func Watch(ctx context.Context, providers []usage.Provider) error {
	ctx, cancel := context.WithCancel(ctx)
	m := newWatchModel(func() report.Report { return usage.Collect(ctx, providers) }, providers, time.Now())
	go fetch(ctx, providers, m.first.updates)
	_, err := tea.NewProgram(m).Run()
	// 最初の取得の途中で終わったときも、子の process を止め、全ての Fetch が返ってから戻る
	cancel()
	for range m.first.updates {
	}
	// raw mode の外から届いた SIGINT も、Ctrl+C のキーと同じく正常な終わりにする
	if errors.Is(err, tea.ErrInterrupted) {
		return nil
	}
	return err
}

func newWatchModel(collect func() report.Report, providers []usage.Provider, start time.Time) watchModel {
	m := watchModel{first: newShowModel(providers, start), collect: collect, viewport: viewport.New(), refreshing: true}
	m.viewport.SetHorizontalStep(8)
	m.viewport.SetContent(m.first.render())
	return m
}

// Init は最初の取得の結果の待ち受けと、1/60 秒ごとの表示の時刻を始める。
func (m watchModel) Init() tea.Cmd {
	return m.first.Init()
}

// fetch は usage を取り、結果を reportMsg として返す command を作る。
func (m watchModel) fetch() tea.Cmd {
	return func() tea.Msg { return reportMsg(m.collect()) }
}

// Update は最初の取得の途中・取得の結果・予約した取り直し・キーの操作・端末の大きさを受ける。
// 1. 最初の取得が終わっていれば何もせず、取得中なら時刻と結果を表示に入れて、そろったら次の取り直しを予約する
// 2. 取得が終わったら表示を差し替え、次の取り直しを予約する
// 3. 最新の予約の時刻になったら取り直す
// 4. q と Ctrl+C は終わり、r は取得中でなければすぐ取り直す
// 5. 端末の大きさが変わったら、操作の案内の 1 行を除いた高さに表示を合わせる
// 6. それ以外のキーは、画面に収まらない表示のスクロールに使う
func (m watchModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	// Step 1: 最初の取得が終わっていれば何もせず、取得中なら時刻と結果を表示に入れて、そろったら次の取り直しを予約する
	case frameMsg, accountMsg, serviceMsg:
		if !m.first.loading() {
			return m, nil
		}
		next, cmd := m.first.Update(msg)
		m.first = next.(showModel)
		m.viewport.SetContent(m.first.render())
		if m.first.loading() {
			return m, cmd
		}
		return m.scheduled()
	// Step 2: 取得が終わったら表示を差し替え、次の取り直しを予約する
	case reportMsg:
		m.viewport.SetContent(Render(report.Report(msg)))
		return m.scheduled()
	// Step 3: 最新の予約の時刻になったら取り直す
	case tickMsg:
		if msg.gen != m.gen || m.refreshing {
			return m, nil
		}
		m.refreshing = true
		return m, m.fetch()
	// Step 4: q と Ctrl+C は終わり、r は取得中でなければすぐ取り直す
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
	// Step 5: 端末の大きさが変わったら、操作の案内の 1 行を除いた高さに表示を合わせる
	case tea.WindowSizeMsg:
		m.viewport.SetWidth(msg.Width)
		m.viewport.SetHeight(msg.Height - 1)
		return m, nil
	}

	// Step 6: それ以外のキーは、画面に収まらない表示のスクロールに使う
	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	return m, cmd
}

// scheduled は取得を終えた状態にし、次の取り直しを予約する。
func (m watchModel) scheduled() (tea.Model, tea.Cmd) {
	m.refreshing = false
	m.gen++
	gen := m.gen
	return m, tea.Tick(RefreshInterval, func(time.Time) tea.Msg { return tickMsg{gen} })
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
