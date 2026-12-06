package view

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

var spinnerStyle = lipgloss.NewStyle().Foreground(lipgloss.Cyan)

// frameMsg は表示の時刻。実行中は 1/60 秒ごとの tea.Tick が、test は 1/60 秒ずつ進めた時刻を渡す
type frameMsg time.Time

type accountMsg struct {
	service, account int
	value            report.Account
}

type serviceMsg struct {
	service int
	value   report.Service
}

// board は取得の途中も含めた、全サービスの表示の状態。
type board struct {
	layouts  []usage.Layout
	services []report.Service
	// fetched は account ごとに、結果が届いたか
	fetched [][]bool
	// pending はサービスごとに、Fetch がまだ返っていないか
	pending []bool
	// spinner の絵と経過の秒数は、実際の時計ではなく start から now までの時間で決める
	start, now, checkedAt time.Time
}

// newBoard は providers の Layout の account を、全て取得中にした board を返す。
func newBoard(providers []usage.Provider, start time.Time) board {
	b := board{start: start, now: start}
	for _, p := range providers {
		l := p.Layout()
		accounts := make([]report.Account, len(l.Accounts))
		for j, name := range l.Accounts {
			accounts[j].Name = name
		}
		b.layouts = append(b.layouts, l)
		b.services = append(b.services, report.Service{Name: l.Service, Accounts: accounts})
		b.fetched = append(b.fetched, make([]bool, len(accounts)))
		b.pending = append(b.pending, true)
	}
	return b
}

// setAccount は i 番目のサービスの j 番目の account に、届いた結果を入れる。
func (b *board) setAccount(i, j int, a report.Account) {
	b.services[i].Accounts[j] = a
	b.fetched[i][j] = true
}

// setService は i 番目のサービスに Fetch の結果を入れ、全てそろったら今の時刻を取得の時刻にする。
func (b *board) setService(i int, s report.Service) {
	b.services[i] = s
	b.pending[i] = false
	if !b.loading() {
		b.checkedAt = b.now
	}
}

func (b board) loading() bool {
	return slices.Contains(b.pending, true)
}

// render はサービスごとの枠と、取得の進み具合か取得の時刻の 1 行を並べる。
// 1. 取得中なら、取れた account の数と、始めてからの秒数を出す
// 2. 全てそろったら、取得の時刻を出す
func (b board) render() string {
	boxes := make([]string, len(b.services))
	for i := range b.services {
		boxes[i] = b.box(i)
	}
	status := "checked at " + b.checkedAt.Format("15:04:05")
	// Step 1: 取得中なら、取れた account の数と、始めてからの秒数を出す
	if b.loading() {
		done, total := 0, 0
		for i, l := range b.layouts {
			// account が 0 件のサービスは、サービスの結果を 1 件と数える
			n := max(1, len(l.Accounts))
			total += n
			if !b.pending[i] {
				done += n
				continue
			}
			for _, f := range b.fetched[i] {
				if f {
					done++
				}
			}
		}
		status = fmt.Sprintf("fetched %d of %d · %.1fs", done, total, b.now.Sub(b.start).Seconds())
	}
	// Step 2: 全てそろったら、取得の時刻を出す
	return lipgloss.JoinVertical(lipgloss.Left, boxes...) + "\n" + footer(status)
}

// box は i 番目のサービスの枠を返す。
// 1. Fetch が返ったサービスは、そろった後と同じ枠にする
// 2. account が 0 件のサービスは、結果が届くまで取得中の 1 行を出す
// 3. それ以外は account ごとに、届いた結果の行か、名前と取得中の 1 行を並べる
func (b board) box(i int) string {
	s := b.services[i]
	// Step 1: Fetch が返ったサービスは、そろった後と同じ枠にする
	if !b.pending[i] {
		return box(s.Name, service(s, b.now))
	}

	// Step 2: account が 0 件のサービスは、結果が届くまで取得中の 1 行を出す
	if len(s.Accounts) == 0 {
		return box(s.Name, []string{b.fetching()})
	}

	// Step 3: それ以外は account ごとに、届いた結果の行か、名前と取得中の 1 行を並べる
	var lines []string
	for j, a := range s.Accounts {
		if b.fetched[i][j] {
			lines = append(lines, account(a, b.now)...)
		} else {
			lines = append(lines, nameStyle.Render(a.Name), b.fetching())
		}
	}
	return box(s.Name, lines)
}

// fetching は spinner と取得中の 1 行を返す。
func (b board) fetching() string {
	frames := spinner.Dot.Frames
	frame := frames[int(b.now.Sub(b.start)/spinner.Dot.FPS)%len(frames)]
	return "  " + spinnerStyle.Render(frame) + mutedStyle.Render("fetching…")
}

type showModel struct {
	board
	// updates は取得の結果の通り道。q で途中で終わっても送る側が止まらないよう、全ての結果の分の buffer を持つ
	updates chan tea.Msg
}

// Show は枠と account の行を先に出し、取れた account から埋め、全てそろったら最後の表示を残して終わる。q か Ctrl+C で途中で終わる。
func Show(ctx context.Context, providers []usage.Provider) error {
	ctx, cancel := context.WithCancel(ctx)
	m := newShowModel(providers, time.Now())
	go fetch(ctx, providers, m.updates)
	_, err := tea.NewProgram(m).Run()
	// 途中で終わったときも、動いている claude などの子の process を止め、全ての Fetch が返ってから戻る
	cancel()
	for range m.updates {
	}
	if errors.Is(err, tea.ErrInterrupted) {
		return nil
	}
	return err
}

func newShowModel(providers []usage.Provider, start time.Time) showModel {
	b := newBoard(providers, start)
	size := len(providers)
	for _, s := range b.services {
		size += len(s.Accounts)
	}
	return showModel{board: b, updates: make(chan tea.Msg, size)}
}

// fetch は providers を並行に呼び、account とサービスの結果を updates に送り、全て返ったら updates を閉じる。
func fetch(ctx context.Context, providers []usage.Provider, updates chan<- tea.Msg) {
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Go(func() {
			s := p.Fetch(ctx, func(j int, a report.Account) { updates <- accountMsg{i, j, a} })
			updates <- serviceMsg{i, s}
		})
	}
	wg.Wait()
	close(updates)
}

// Init は取得の結果の待ち受けと、1/60 秒ごとの表示の時刻を始める。
func (m showModel) Init() tea.Cmd {
	return tea.Batch(m.next(), frame())
}

// next は updates の次の結果を待つ command を返す。
func (m showModel) next() tea.Cmd {
	return func() tea.Msg { return <-m.updates }
}

func frame() tea.Cmd {
	return tea.Tick(time.Second/60, func(t time.Time) tea.Msg { return frameMsg(t) })
}

// Update は表示の時刻・取得の結果・キーを受ける。
// 1. 表示の時刻を進め、取得中なら次の時刻を予約する
// 2. account の結果は、その account の行に入れる
// 3. サービスの結果を入れ、全てそろったら終わる
// 4. q と Ctrl+C は途中で終わる
func (m showModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	// Step 1: 表示の時刻を進め、取得中なら次の時刻を予約する
	case frameMsg:
		m.now = time.Time(msg)
		if !m.loading() {
			return m, nil
		}
		return m, frame()
	// Step 2: account の結果は、その account の行に入れる
	case accountMsg:
		m.setAccount(msg.service, msg.account, msg.value)
		return m, m.next()
	// Step 3: サービスの結果を入れ、全てそろったら終わる
	case serviceMsg:
		m.setService(msg.service, msg.value)
		if !m.loading() {
			return m, tea.Quit
		}
		return m, m.next()
	// Step 4: q と Ctrl+C は途中で終わる
	case tea.KeyPressMsg:
		if s := msg.String(); s == "q" || s == "ctrl+c" {
			return m, tea.Quit
		}
	}
	return m, nil
}

// View は board の表示を、画面を切り替えずに出す。
func (m showModel) View() tea.View {
	// bubbletea は終わる時に最後の行の頭から下を消すので、空の行を 1 つ足して最後の行を残す
	return tea.NewView(m.render() + "\n")
}
