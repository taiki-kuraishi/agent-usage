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
	// Accounts は取得の前に出す account の名前（claude・codex は dir で、取得の後は email に変わる）。0 件のサービスは、Fetch が Service.Error で理由を返す
	Accounts []string
	// Rows は account ごとに枠を並べる行数。枠がこれより多ければ、表示は最後の行にまとめる
	Rows int
}

// Provider は 1 つのサービスの usage を、そのサービスのアカウントごとに取る。
type Provider interface {
	Layout() Layout
	Fetch(ctx context.Context) report.Service
}

// Collect は providers を並行に呼び、渡した順の Report を返す。
func Collect(ctx context.Context, providers []Provider) report.Report {
	services := make([]report.Service, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Go(func() { services[i] = p.Fetch(ctx) })
	}
	wg.Wait()
	return report.Report{CheckedAt: time.Now(), Services: services}
}
