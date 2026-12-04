package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"charm.land/fang/v2"
	"charm.land/lipgloss/v2"
	"github.com/spf13/cobra"

	"github.com/taiki-kuraishi/agent-usage/internal/provider/agy"
	"github.com/taiki-kuraishi/agent-usage/internal/provider/claude"
	"github.com/taiki-kuraishi/agent-usage/internal/provider/codex"
	"github.com/taiki-kuraishi/agent-usage/internal/provider/opencodego"
	"github.com/taiki-kuraishi/agent-usage/internal/usage"
	"github.com/taiki-kuraishi/agent-usage/internal/view"
)

func main() {
	var opts options
	cmd := &cobra.Command{
		Use:   "au",
		Short: "Show the usage of claude, codex, agy and OpenCode Go accounts",
		Long: "Shows the usage of every claude and codex account signed in on this machine\n" +
			"(the default config dirs and the Orca account dirs), of the agy login,\n" +
			"and of every OpenCode Go API key set as " + opencodego.KeyEnvPrefix + "<NAME>.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd.Context(), opts) },
	}
	cmd.Flags().BoolVar(&opts.json, "json", false, "print the usage as JSON without decoration")
	cmd.Flags().StringArrayVar(&opts.claudeDirs, "claude-dir", nil, "also read this claude config dir (CLAUDE_CONFIG_DIR); repeatable")
	cmd.Flags().StringArrayVar(&opts.codexDirs, "codex-dir", nil, "also read this codex home (CODEX_HOME); repeatable")
	if err := fang.Execute(context.Background(), cmd); err != nil {
		os.Exit(1)
	}
}

type options struct {
	json       bool
	claudeDirs []string
	codexDirs  []string
}

// run は claude・codex・agy・opencode-go の usage を集めて出す。
// 1. 探す dir と key を決め、サービスごとの provider を作る
// 2. provider を並行に呼んで usage を集める
// 3. --json なら JSON を出して終わる
// 4. それ以外は枠と bar の表示を出す
func run(ctx context.Context, opts options) error {
	// Step 1: 探す dir と key を決め、サービスごとの provider を作る
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	orca := orcaDataDirs(home)
	providers := []usage.Provider{
		claude.New(home, orca, opts.claudeDirs),
		codex.New(home, orca, opts.codexDirs),
		agy.New(),
		opencodego.New(opencodego.KeysFromEnv(os.Environ())),
	}

	// Step 2: provider を並行に呼んで usage を集める
	report := usage.Collect(ctx, providers)

	// Step 3: --json なら JSON を出して終わる
	if opts.json {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}

	// Step 4: それ以外は枠と bar の表示を出す
	_, err = lipgloss.Println(view.Render(report))
	return err
}

// orcaDataDirs は Orca がアカウント別の dir を作る userData の候補を返す（無い dir は provider が読み飛ばす）。
// Orca の CLI（stablyai/orca の src/cli/runtime/profile/metadata.ts）と同じく ORCA_USER_DATA_PATH を先に見る。
// headless の orcad は ORCA_USER_DATA、dev-pod の Orca は ~/.local/share/orca、desktop は OS ごとの Electron の userData を使う。
func orcaDataDirs(home string) []string {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	desktop := filepath.Join(home, "Library", "Application Support", "orca")
	if runtime.GOOS != "darwin" {
		configHome := os.Getenv("XDG_CONFIG_HOME")
		if configHome == "" {
			configHome = filepath.Join(home, ".config")
		}
		desktop = filepath.Join(configHome, "orca")
	}
	var dirs []string
	for _, d := range []string{os.Getenv("ORCA_USER_DATA_PATH"), os.Getenv("ORCA_USER_DATA"), filepath.Join(dataHome, "orca"), desktop} {
		if d != "" && !slices.Contains(dirs, filepath.Clean(d)) {
			dirs = append(dirs, filepath.Clean(d))
		}
	}
	return dirs
}
