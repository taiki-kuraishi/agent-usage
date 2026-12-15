package account

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/taiki-kuraishi/agent-usage/internal/config"
)

func TestRemove(t *testing.T) {
	t.Run("名前の key を消し、provider の key が無くなれば provider ごと消す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		save(t, path, config.Accounts{"opencode-go": {"work": {Key: "key-work"}}})

		// Act
		_, err := runAccount(t, "", "remove", "opencode-go", "work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		if got := load(t, path); !reflect.DeepEqual(got, config.Accounts{}) {
			t.Errorf("accounts = %+v, want empty", got)
		}
	})

	t.Run("au の dir の account は、ログアウトしてから dir を消して登録を外す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		dir := filepath.Join(filepath.Dir(path), "codex", "work")
		mkdir(t, dir)
		save(t, path, config.Accounts{"codex": {"work": {Dir: dir}}})
		log := fakeCLI(t, "codex", `logout) ;;`)

		// Act
		_, err := runAccount(t, "", "remove", "codex", "work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		if got := load(t, path); !reflect.DeepEqual(got, config.Accounts{}) {
			t.Errorf("accounts = %+v, want empty", got)
		}
		if got, want := log(), "logout in "+dir+" key=\n"; got != want {
			t.Errorf("codex calls =\n%s\nwant\n%s", got, want)
		}
		if exists(t, dir) {
			t.Errorf("%s is kept, want it deleted", dir)
		}
	})

	t.Run("agy の au の dir の account は、logout してから dir を消して登録を外す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		dir := filepath.Join(filepath.Dir(path), "agy", "work")
		mkdir(t, dir)
		save(t, path, config.Accounts{"agy": {"work": {Dir: dir}}})
		log := fakeAgyCLI(t, `logout) ;;`)

		// Act
		_, err := runAccount(t, "", "remove", "agy", "work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		if got := load(t, path); !reflect.DeepEqual(got, config.Accounts{}) {
			t.Errorf("accounts = %+v, want empty", got)
		}
		if got, want := log(), "logout in "+dir+"\n"; got != want {
			t.Errorf("agy calls =\n%s\nwant\n%s", got, want)
		}
		if exists(t, dir) {
			t.Errorf("%s is kept, want it deleted", dir)
		}
	})

	t.Run("外から登録した dir は、登録だけを外して dir を残す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		left := mkdir(t, t.TempDir())
		save(t, path, config.Accounts{"claude": {"work": {Dir: filepath.Dir(left)}}})

		// Act
		_, err := runAccount(t, "", "remove", "claude", "work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		if got := load(t, path); !reflect.DeepEqual(got, config.Accounts{}) {
			t.Errorf("accounts = %+v, want empty", got)
		}
		if !exists(t, left) {
			t.Errorf("%s is deleted, want it kept", left)
		}
	})

	t.Run("ログアウトが失敗したら、dir と登録を残す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		dir := filepath.Join(filepath.Dir(path), "claude", "work")
		left := mkdir(t, dir)
		accounts := config.Accounts{"claude": {"work": {Dir: dir}}}
		save(t, path, accounts)
		fakeCLI(t, "claude", `"auth logout") exit 1 ;;`)

		// Act
		_, err := runAccount(t, "", "remove", "claude", "work")

		// Assert
		if got, want := err.Error(), "claude sign-out failed, so the account is kept: exit status 1"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
		if got := load(t, path); !reflect.DeepEqual(got, accounts) {
			t.Errorf("accounts = %+v, want %+v", got, accounts)
		}
		if !exists(t, left) {
			t.Errorf("%s is deleted, want it kept", left)
		}
	})

	t.Run("登録されていない名前は、無いと返す", func(t *testing.T) {
		// Arrange
		path := isolate(t)

		// Act
		_, err := runAccount(t, "", "remove", "opencode-go", "work")

		// Assert
		if got, want := err.Error(), "no opencode-go account named work in "+path; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
	})
}

func TestRemoveCompletion(t *testing.T) {
	t.Run("2 つ目の引数に、その provider で登録した名前だけを名前の順に補完する", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		save(t, path, config.Accounts{
			"codex":       {"work": {Dir: "/w"}, "home": {Dir: "/h"}},
			"opencode-go": {"other": {Key: "key-other"}},
		})

		// Act
		out, err := runAccount(t, "", "__complete", "remove", "codex", "")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		if want := "home\nwork\n:4\n"; out != want {
			t.Errorf("completion =\n%s\nwant\n%s", out, want)
		}
	})

	t.Run("一覧が壊れていれば、エラーを出さずに何も補完しない", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}

		// Act
		out, err := runAccount(t, "", "__complete", "remove", "codex", "")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		if want := ":4\n"; out != want {
			t.Errorf("completion =\n%s\nwant\n%s", out, want)
		}
	})
}
