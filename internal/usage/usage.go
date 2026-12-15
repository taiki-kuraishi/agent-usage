package usage

import (
	"context"
	"sync"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

// Layout は取得の前に分かる、1 つのサービスの表示の骨組み。
type Layout struct {
	Service string
	// Accounts は取得の前に出す account の名前（claude・codex は dir、agy は既定のログインの名前か dir で、取得の後に email が分かれば email に変わる）。0 件のサービスは、Fetch が返るまでサービスごと取得中にする
	Accounts []string
}

// Provider は 1 つのサービスの usage を、そのサービスのアカウントごとに取る。
type Provider interface {
	Layout() Layout
	// Fetch は account が取れるたびに、Layout の Accounts の何番目かと結果を done に渡し、最後にサービスの結果を返す。Layout の Accounts が 0 件なら done を呼ばない
	Fetch(ctx context.Context, done func(i int, a report.Account)) report.Service
}

// Collect は providers を並行に呼び、渡した順の Report を返す。
func Collect(ctx context.Context, providers []Provider) report.Report {
	services := make([]report.Service, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Go(func() { services[i] = p.Fetch(ctx, func(int, report.Account) {}) })
	}
	wg.Wait()
	return report.Report{CheckedAt: time.Now(), Services: services}
}
