package main

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/taiki-kuraishi/agent-usage/internal/report"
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
			"and of every OpenCode Go API key registered with au account add opencode-go\n" +
			"or set as " + opencodego.KeyEnvPrefix + "<NAME> (the environment variable wins for the same name).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd.Context(), opts) },
	}
	cmd.Flags().BoolVar(&opts.json, "json", false, "print the usage as JSON without decoration")
	cmd.Flags().BoolVar(&opts.watch, "watch", false, fmt.Sprintf("keep the screen open and refresh every %s (r refreshes now, q quits)", view.RefreshInterval))
	cmd.Flags().StringArrayVar(&opts.claudeDirs, "claude-dir", nil, "also read this claude config dir (CLAUDE_CONFIG_DIR); repeatable")
	cmd.Flags().StringArrayVar(&opts.codexDirs, "codex-dir", nil, "also read this codex home (CODEX_HOME); repeatable")
	cmd.MarkFlagsMutuallyExclusive("json", "watch")
	cmd.AddCommand(newAccountCmd())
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
// 3. usage を集め、--json なら JSON を出して終わる
// 4. それ以外は枠と bar の表示を出す
func run(ctx context.Context, opts options) error {
	// Step 1: 探す dir と key を決め、サービスごとの provider を作る
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path, err := configPath()
	if err != nil {
		return err
	}
	c, err := loadConfig(path)
	if err != nil {
		return err
	}
	orca := orcaDataDirs(home)
	providers := []usage.Provider{
		claude.New(home, orca, opts.claudeDirs),
		codex.New(home, orca, opts.codexDirs),
		agy.New(),
		opencodego.New(opencodeKeys(c["opencode-go"], os.Environ())),
	}

	// Step 2: --watch なら、画面を開いたまま取り直し続ける
	collect := func() report.Report { return usage.Collect(ctx, providers) }
	if opts.watch {
		return view.Watch(collect)
	}

	// Step 3: usage を集め、--json なら JSON を出して終わる
	r := collect()
	if opts.json {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(r)
	}

	// Step 4: それ以外は枠と bar の表示を出す
	_, err = lipgloss.Println(view.Render(r))
	return err
}

// orcaDataDirs は Orca がアカウント別の dir を作る userData のうち、ある dir を返す。
// 1. Orca の CLI（src/cli/runtime/profile/metadata.ts）と同じく ORCA_USER_DATA_PATH を先に、headless の orcad（src/main/orcad/host-runtime/orcad-app-paths.ts）の ORCA_USER_DATA・$XDG_DATA_HOME/Orca・~/.orca を次に、dev-pod の Orca が使う ~/.local/share/orca と desktop の Electron の userData を最後に並べる
// 2. 無い dir と、同じ dir を指す path（macOS の大文字と小文字の違いなど）を除く
func orcaDataDirs(home string) []string {
	// Step 1: Orca の CLI・headless の orcad・dev-pod・desktop の userData を並べる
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
	candidates := []string{os.Getenv("ORCA_USER_DATA_PATH"), os.Getenv("ORCA_USER_DATA"), filepath.Join(dataHome, "Orca"), filepath.Join(home, ".orca"), filepath.Join(dataHome, "orca"), desktop}

	// Step 2: 無い dir と、同じ dir を指す path を除く
	var dirs []string
	var seen []os.FileInfo
	for _, d := range candidates {
		info, err := os.Stat(d)
		if d == "" || err != nil || slices.ContainsFunc(seen, func(s os.FileInfo) bool { return os.SameFile(s, info) }) {
			continue
		}
		seen = append(seen, info)
		dirs = append(dirs, filepath.Clean(d))
	}
	return dirs
}
