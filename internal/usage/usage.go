package usage

import (
	"context"
	"sync"
	"time"

	"github.com/taiki-kuraishi/agent-usage/internal/report"
)

// Provider は 1 つのサービスの usage を、そのサービスのアカウントごとに取る。
type Provider interface {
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
