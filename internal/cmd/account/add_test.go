package account

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/taiki-kuraishi/agent-usage/internal/config"
)

func TestAdd(t *testing.T) {
	t.Run("stdin の key を名前を小文字にして保存する", func(t *testing.T) {
		// Arrange
		path := isolate(t)

		// Act
		_, err := runAccount(t, "key-work\n", "add", "opencode-go", "Work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := config.Accounts{"opencode-go": {"work": {Key: "key-work"}}}
		if got := load(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("accounts = %+v, want %+v", got, want)
		}
	})

	t.Run("同じ名前の key は置き換え、他の名前の key は残す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		save(t, path, config.Accounts{"opencode-go": {"work": {Key: "key-old"}, "personal": {Key: "key-personal"}}})

		// Act
		_, err := runAccount(t, "key-new", "add", "opencode-go", "work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := config.Accounts{"opencode-go": {"work": {Key: "key-new"}, "personal": {Key: "key-personal"}}}
		if got := load(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("accounts = %+v, want %+v", got, want)
		}
	})

	t.Run("claude の DIR を絶対 path にして保存する", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		dir := t.TempDir()
		t.Chdir(filepath.Dir(dir))

		// Act
		_, err := runAccount(t, "", "add", "claude", "work", filepath.Base(dir))

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := config.Accounts{"claude": {"work": {Dir: dir}}}
		if got := load(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("accounts = %+v, want %+v", got, want)
		}
	})

	t.Run("DIR の無い claude は、au の dir を 700 で作り、環境の API key を除いてログインしてから登録する", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		log := fakeCLI(t, "claude", claudeSignIn)
		t.Setenv("ANTHROPIC_API_KEY", "key-env")
		dir := filepath.Join(filepath.Dir(path), "claude", "work")

		// Act
		_, err := runAccount(t, "", "add", "claude", "Work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := config.Accounts{"claude": {"work": {Dir: dir}}}
		if got := load(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("accounts = %+v, want %+v", got, want)
		}
		if got, want := log(), "auth login in "+dir+" key=\nauth status --json in "+dir+" key=\n"; got != want {
			t.Errorf("claude calls =\n%s\nwant\n%s", got, want)
		}
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Errorf("dir mode = %o, want 700", got)
		}
	})

	t.Run("DIR の無い codex は、au の dir で device code のログインをし、login status が 0 なら登録する", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		log := fakeCLI(t, "codex", `"login --device-auth") touch "$CODEX_HOME/auth.json" ;;
"login status") [ -e "$CODEX_HOME/auth.json" ] || exit 1 ;;`)
		dir := filepath.Join(filepath.Dir(path), "codex", "work")

		// Act
		_, err := runAccount(t, "", "add", "codex", "work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := config.Accounts{"codex": {"work": {Dir: dir}}}
		if got := load(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("accounts = %+v, want %+v", got, want)
		}
		if got, want := log(), "login --device-auth in "+dir+" key=\nlogin status in "+dir+" key=\n"; got != want {
			t.Errorf("codex calls =\n%s\nwant\n%s", got, want)
		}
	})

	t.Run("DIR の無い agy は、au の dir を 700 で作り、HOME にして login --no-browser でログインしてから登録する", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		log := fakeAgyCLI(t, agySignIn)
		dir := filepath.Join(filepath.Dir(path), "agy", "work")

		// Act
		_, err := runAccount(t, "", "add", "agy", "Work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := config.Accounts{"agy": {"work": {Dir: dir}}}
		if got := load(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("accounts = %+v, want %+v", got, want)
		}
		if got, want := log(), "login --no-browser in "+dir+"\nlogin --status in "+dir+"\n"; got != want {
			t.Errorf("agy calls =\n%s\nwant\n%s", got, want)
		}
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Errorf("dir mode = %o, want 700", got)
		}
	})

	t.Run("ログインが失敗したら、登録せずに作った dir を消す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		fakeCLI(t, "claude", `"auth login") exit 130 ;;`)
		dir := filepath.Join(filepath.Dir(path), "claude", "work")

		// Act
		_, err := runAccount(t, "", "add", "claude", "work")

		// Assert
		if got, want := err.Error(), "claude sign-in failed: exit status 130"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
		if exists(t, dir) {
			t.Errorf("%s is kept, want it deleted", dir)
		}
	})

	t.Run("ログインが終わっても未ログインなら、登録せずに作った dir を消し、ログインが終わっていないと返す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		fakeCLI(t, "claude", `"auth status --json") echo '{"loggedIn":false}'; exit 1 ;;`)
		dir := filepath.Join(filepath.Dir(path), "claude", "work")

		// Act
		_, err := runAccount(t, "", "add", "claude", "work")

		// Assert
		if got, want := err.Error(), "the claude sign-in has not finished; run au account add claude work again"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
		if exists(t, dir) {
			t.Errorf("%s is kept, want it deleted", dir)
		}
	})

	t.Run("登録に無い au の dir が残っていれば、中身を残したままその dir でログインする", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		dir := filepath.Join(filepath.Dir(path), "claude", "work")
		left := mkdir(t, dir)
		log := fakeCLI(t, "claude", claudeSignIn)

		// Act
		_, err := runAccount(t, "", "add", "claude", "work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		if got, want := log(), "auth login in "+dir+" key=\nauth status --json in "+dir+" key=\n"; got != want {
			t.Errorf("claude calls =\n%s\nwant\n%s", got, want)
		}
		if !exists(t, left) {
			t.Errorf("%s is deleted, want it kept", left)
		}
	})

	t.Run("au の dir での再ログインが失敗したら、dir と前の登録を残す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		dir := filepath.Join(filepath.Dir(path), "claude", "work")
		left := mkdir(t, dir)
		accounts := config.Accounts{"claude": {"work": {Dir: dir}}}
		save(t, path, accounts)
		fakeCLI(t, "claude", `"auth login") exit 1 ;;`)

		// Act
		_, err := runAccount(t, "", "add", "claude", "work")

		// Assert
		if got, want := err.Error(), "claude sign-in failed: exit status 1"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
		if got := load(t, path); !reflect.DeepEqual(got, accounts) {
			t.Errorf("accounts = %+v, want %+v", got, accounts)
		}
		if !exists(t, left) {
			t.Errorf("%s is deleted, want it kept", left)
		}
	})

	t.Run("外から登録した dir は、au の dir でログインして置き換える", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		save(t, path, config.Accounts{"claude": {"work": {Dir: t.TempDir()}}})
		fakeCLI(t, "claude", claudeSignIn)

		// Act
		_, err := runAccount(t, "", "add", "claude", "work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := config.Accounts{"claude": {"work": {Dir: filepath.Join(filepath.Dir(path), "claude", "work")}}}
		if got := load(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("accounts = %+v, want %+v", got, want)
		}
	})

	t.Run("ログインの間に別の au が登録したアカウントを残して保存する", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		fakeCLI(t, "claude", `"auth login") touch "$CLAUDE_CONFIG_DIR/.credentials.json"; echo '{"opencode-go":{"other":{"key":"key-other"}}}' >"`+path+`" ;;
"auth status --json") echo '{"loggedIn":true}' ;;`)

		// Act
		_, err := runAccount(t, "", "add", "claude", "work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := config.Accounts{"claude": {"work": {Dir: filepath.Join(filepath.Dir(path), "claude", "work")}}, "opencode-go": {"other": {Key: "key-other"}}}
		if got := load(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("accounts = %+v, want %+v", got, want)
		}
	})

	t.Run("codex の DIR が空なら、cwd を登録せずに DIR を求める", func(t *testing.T) {
		// Arrange
		isolate(t)

		// Act
		_, err := runAccount(t, "", "add", "codex", "work", "")

		// Assert
		if got, want := err.Error(), "give the config dir of the codex account as DIR, or leave DIR out to sign in"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
	})

	t.Run("agy に DIR を付けると、agy login でログインすると返す", func(t *testing.T) {
		// Arrange
		isolate(t)

		// Act
		_, err := runAccount(t, "", "add", "agy", "work", t.TempDir())

		// Assert
		if got, want := err.Error(), "no DIR for agy; au signs in with agy login"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
	})

	t.Run("opencode-go に DIR を付けると、key を聞くと返す", func(t *testing.T) {
		// Arrange
		isolate(t)

		// Act
		_, err := runAccount(t, "key-work", "add", "opencode-go", "work", t.TempDir())

		// Assert
		if got, want := err.Error(), "no DIR for opencode-go; au asks for the API key"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
	})

	t.Run("壊れた file なら、key を読む前に、中身を出さずに直すか消すよう返す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`{"opencode-go": {"work": {"key": "key-secret"`), 0o600); err != nil {
			t.Fatal(err)
		}

		// Act
		_, err := runAccount(t, "", "add", "opencode-go", "work")

		// Assert
		if got, want := err.Error(), "the account list in "+path+" is not valid; fix or delete it"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
	})
}
