package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"charm.land/fang/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/taiki-kuraishi/agent-usage/internal/cmd/account"
	"github.com/taiki-kuraishi/agent-usage/internal/config"
	"github.com/taiki-kuraishi/agent-usage/internal/provider/agy"
	"github.com/taiki-kuraishi/agent-usage/internal/provider/claude"
	"github.com/taiki-kuraishi/agent-usage/internal/provider/codex"
	"github.com/taiki-kuraishi/agent-usage/internal/provider/opencodego"
	"github.com/taiki-kuraishi/agent-usage/internal/report"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
	"github.com/taiki-kuraishi/agent-usage/internal/view"
)

func main() {
	var opts options
	cmd := &cobra.Command{
		Use:   "au",
		Short: "Show the usage of claude, codex, agy and OpenCode Go accounts",
		Long: "Shows the usage of the claude and codex accounts in the default config dirs\n" +
			"(only when signed in) and of those added with au account add,\n" +
			"of the agy login, and of every OpenCode Go API key registered with au account add opencode-go.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd.Context(), opts) },
	}
	cmd.Flags().BoolVar(&opts.json, "json", false, "print the usage as JSON without decoration")
	cmd.Flags().BoolVar(&opts.watch, "watch", false, fmt.Sprintf("keep the screen open and refresh every %s (r refreshes now, q quits)", view.RefreshInterval))
	cmd.Flags().StringArrayVar(&opts.claudeDirs, "claude-dir", nil, "also read this claude config dir (CLAUDE_CONFIG_DIR) without registering it; repeatable")
	cmd.Flags().StringArrayVar(&opts.codexDirs, "codex-dir", nil, "also read this codex home (CODEX_HOME) without registering it; repeatable")
	cmd.MarkFlagsMutuallyExclusive("json", "watch")
	cmd.AddCommand(account.NewCmd())
	if err := fang.Execute(context.Background(), cmd); err != nil {
		os.Exit(1)
	}
}

type options struct {
	json       bool
	watch      bool
	claudeDirs []string
	codexDirs  []string
}

// run は claude・codex・agy・opencode-go の usage を集めて出す。
// 1. 探す dir と key を決め、サービスごとの provider を作る
// 2. --watch なら、画面を開いたまま取り直し続ける
// 3. 入力と出力が端末なら、枠と account の行を先に出し、取れた account から埋める
// 4. usage を集め、--json なら JSON を出して終わる
// 5. それ以外は、そろった枠と bar の表示を 1 回だけ出す
func run(ctx context.Context, opts options) error {
	// Step 1: 探す dir と key を決め、サービスごとの provider を作る
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path, err := config.Path()
	if err != nil {
		return err
	}
	accounts, err := config.Load(path)
	if err != nil {
		return err
	}
	providers := []usage.Provider{
		claude.New(home, append(accounts.Dirs("claude"), opts.claudeDirs...)),
		codex.New(home, append(accounts.Dirs("codex"), opts.codexDirs...)),
		agy.New(),
		opencodego.New(opencodego.Keys(accounts.Keys("opencode-go"))),
	}

	// Step 2: --watch なら、画面を開いたまま取り直し続ける
	collect := func() report.Report { return usage.Collect(ctx, providers) }
	if opts.watch {
		return view.Watch(collect)
	}

	// Step 3: 入力と出力が端末なら、枠と account の行を先に出し、取れた account から埋める
	if !opts.json && term.IsTerminal(os.Stdout.Fd()) && term.IsTerminal(os.Stdin.Fd()) {
		return view.Show(ctx, providers)
	}

	// Step 4: usage を集め、--json なら JSON を出して終わる
	r := collect()
	if opts.json {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(r)
	}

	// Step 5: それ以外は、そろった枠と bar の表示を 1 回だけ出す
	_, err = lipgloss.Println(view.Render(r))
	return err
}
