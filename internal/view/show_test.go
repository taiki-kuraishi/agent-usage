package view

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
)

var update = flag.Bool("update", false, "testdata の golden を今の表示で書き直す")

type fakeProvider usage.Layout

func (p fakeProvider) Layout() usage.Layout { return usage.Layout(p) }

func (p fakeProvider) Fetch(context.Context, func(int, report.Account)) report.Service {
	return report.Service{Name: p.Service}
}

// blockingProvider は ctx が止められるまで返らない Provider。
type blockingProvider struct{}

func (blockingProvider) Layout() usage.Layout {
	return usage.Layout{Service: "claude", Accounts: []string{"/a"}}
}

func (blockingProvider) Fetch(ctx context.Context, done func(int, report.Account)) report.Service {
	<-ctx.Done()
	done(0, report.Account{Name: "/a", Error: ctx.Err().Error()})
	return report.Service{Name: "claude"}
}

func TestFetch(t *testing.T) {
	t.Run("途中で ctx を止めると、取得中の Fetch が返って updates が閉じる", func(t *testing.T) {
		// Arrange
		ctx, cancel := context.WithCancel(context.Background())
		providers := []usage.Provider{blockingProvider{}, blockingProvider{}}
		m := newShowModel(providers, time.Now())
		go fetch(ctx, providers, m.updates)

		// Act
		cancel()
		var got int
		for range m.updates {
			got++
		}

		// Assert
		if got != 4 {
			t.Errorf("updates got %d messages, want 4 (2 accounts and 2 services)", got)
		}
	})
}

// scenario は 4 つのサービスの取得の筋書きと、frame ごとに届く取得の結果を返す。
func scenario() (time.Time, []usage.Provider, map[int][]tea.Msg) {
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { t := start.Add(d); return &t }
	providers := []usage.Provider{
		fakeProvider{Service: "claude", Accounts: []string{"/home/me/.claude", "/home/me/work/claude"}},
		fakeProvider{Service: "codex", Accounts: []string{"/home/me/.codex"}},
		fakeProvider{Service: "agy", Accounts: []string{"signed-in account", "/home/me/.config/agent-usage/agy/work"}},
		fakeProvider{Service: "opencode-go"},
	}
	agyLogin := report.Account{Name: "me@example.com", Windows: []report.Window{
		{Name: "Gemini Models 5h", UsedPercent: 8, ResetsAt: at(2 * time.Hour)},
		{Name: "Gemini Models weekly", UsedPercent: 77, ResetsAt: at(5 * 24 * time.Hour)},
	}}
	agyWork := report.Account{Name: "/home/me/.config/agent-usage/agy/work", Error: "not signed in; sign in again with au account add agy work"}
	codex := report.Account{Name: "me@example.com", Plan: "pro", Windows: []report.Window{{Name: "weekly", UsedPercent: 40, ResetsAt: at(76 * time.Hour)}}}
	work := report.Account{Name: "/home/me/work/claude", Error: "not signed in; sign in with au account add claude <NAME>, or run claude with this config dir"}
	me := report.Account{Name: "me@example.com", Plan: "max_5x", Windows: []report.Window{
		{Name: "5h", UsedPercent: 25, ResetsAt: at(150 * time.Minute)},
		{Name: "weekly", UsedPercent: 61, ResetsAt: at(98 * time.Hour)},
		{Name: "opus weekly", UsedPercent: 85, ResetsAt: at(98 * time.Hour)},
		{Name: "sonnet weekly", UsedPercent: 10, ResetsAt: at(98 * time.Hour)},
	}}
	arrivals := map[int][]tea.Msg{
		1:   {serviceMsg{3, report.Service{Name: "opencode-go", Error: "no API key: run au account add opencode-go <NAME>"}}},
		12:  {accountMsg{1, 0, codex}, serviceMsg{1, report.Service{Name: "codex", Accounts: []report.Account{codex}}}},
		40:  {accountMsg{0, 1, work}, accountMsg{2, 0, agyLogin}},
		55:  {accountMsg{2, 1, agyWork}, serviceMsg{2, report.Service{Name: "agy", Accounts: []report.Account{agyLogin, agyWork}}}},
		150: {accountMsg{0, 0, me}, serviceMsg{0, report.Service{Name: "claude", Accounts: []report.Account{me, work}}}},
	}
	return start, providers, arrivals
}

// play は m を 0〜180 frame まで 1/60 秒ずつ進め、frame ごとに arrivals の結果を渡し、各 frame の画面を文字で返す。
func play(m tea.Model, start time.Time, arrivals map[int][]tea.Msg) []string {
	var frames []string
	for n := range 181 {
		m, _ = m.Update(frameMsg(start.Add(time.Duration(n) * time.Second / 60)))
		for _, msg := range arrivals[n] {
			m, _ = m.Update(msg)
		}
		frames = append(frames, ansi.Strip(strings.TrimSuffix(m.View().Content, "\n")))
	}
	return frames
}

// golden は 0・1・18・60・180 frame の画面を testdata/<prefix>-<frame>.golden と比べる。-update なら書き直す。
func golden(t *testing.T, prefix string, frames []string) {
	t.Helper()
	for _, n := range []int{0, 1, 18, 60, 180} {
		path := filepath.Join("testdata", fmt.Sprintf("%s-%03d.golden", prefix, n))
		if *update {
			if err := os.WriteFile(path, []byte(frames[n]), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if frames[n] != string(want) {
			t.Errorf("frame %d =\n%s\nwant (%s)\n%s", n, frames[n], path, want)
		}
	}
}

func TestShowModel(t *testing.T) {
	t.Run("決めた時刻の画面が golden と同じで、幅は全ての時刻で同じ、行の数は結果が届いた時刻でだけ増える", func(t *testing.T) {
		// Arrange
		start, providers, arrivals := scenario()

		// Act
		frames := play(newShowModel(providers, start), start, arrivals)

		// Assert
		for n, f := range frames {
			for i, line := range strings.Split(f, "\n") {
				if w := ansi.StringWidth(line); w != boxWidth {
					t.Errorf("frame %d line %d width = %d, want %d", n, i, w, boxWidth)
				}
			}
			if n == 0 {
				continue
			}
			lines, before := strings.Count(f, "\n"), strings.Count(frames[n-1], "\n")
			if lines < before || (arrivals[n] == nil && lines != before) {
				t.Errorf("frame %d has %d lines, frame %d has %d (results arrived: %v)", n, lines, n-1, before, arrivals[n] != nil)
			}
		}
		golden(t, "frame", frames)
	})
}
