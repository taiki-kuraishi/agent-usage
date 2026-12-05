package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/taiki-kuraishi/agent-usage/internal/provider/opencodego"
)

// isolate は設定の dir を一時 dir にし、config.json の path を返す。
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	return filepath.Join(dir, "agent-usage", "config.json")
}

// runAccount は au account に args と stdin を渡して動かし、stdout とエラーを返す。
func runAccount(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	cmd := newAccountCmd()
	cmd.SetArgs(args)
	cmd.SetIn(strings.NewReader(stdin))
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	err := cmd.Execute()
	return out.String(), err
}

func save(t *testing.T, path string, c config) {
	t.Helper()
	if err := c.save(path); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, path string) config {
	t.Helper()
	c, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestAccountAdd(t *testing.T) {
	t.Run("stdin の key を名前を小文字にして保存し、file を 600・既にある dir も 700 にする", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		// Act
		_, err := runAccount(t, "key-work\n", "add", "opencode-go", "Work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := config{"opencode-go": {"work": {Key: "key-work"}}}
		if got := load(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("config = %+v, want %+v", got, want)
		}
		if got := [2]os.FileMode{mode(t, path), mode(t, filepath.Dir(path))}; got != [2]os.FileMode{0o600, 0o700} {
			t.Errorf("file and dir mode = %o, want [600 700]", got)
		}
	})

	t.Run("同じ名前の key は置き換え、他の名前の key は残す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		save(t, path, config{"opencode-go": {"work": {Key: "key-old"}, "personal": {Key: "key-personal"}}})

		// Act
		_, err := runAccount(t, "key-new", "add", "opencode-go", "work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := config{"opencode-go": {"work": {Key: "key-new"}, "personal": {Key: "key-personal"}}}
		if got := load(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("config = %+v, want %+v", got, want)
		}
	})

	t.Run("壊れた file は、中身を出さずに直すか消すよう返す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`{"opencode-go": {"work": {"key": "key-secret"`), 0o600); err != nil {
			t.Fatal(err)
		}

		// Act
		_, err := runAccount(t, "key-new", "add", "opencode-go", "work")

		// Assert
		if got, want := err.Error(), "the account list in "+path+" is not valid; fix or delete it"; got != want {
			t.Errorf("error = %q, want %q", got, want)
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
		want := config{"claude": {"work": {Dir: dir}}}
		if got := load(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("config = %+v, want %+v", got, want)
		}
	})

	t.Run("codex の DIR が空なら、cwd を登録せずに DIR を求める", func(t *testing.T) {
		// Arrange
		isolate(t)

		// Act
		_, err := runAccount(t, "", "add", "codex", "work", "")

		// Assert
		if got, want := err.Error(), "give the config dir of the codex account as DIR"; got != want {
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
}

func TestAccountList(t *testing.T) {
	t.Run("provider と名前の順に、dir と、key を出さずに登録済みとだけ並べる", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		save(t, path, config{
			"opencode-go": {"work": {Key: "key-work"}, "personal": {Key: "key-personal"}},
			"codex":       {"work": {Dir: "/home/u/.codex-work"}},
		})

		// Act
		out, err := runAccount(t, "", "list")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		want := "codex        work      /home/u/.codex-work\nopencode-go  personal  API key saved\nopencode-go  work      API key saved\n"
		if out != want {
			t.Errorf("list =\n%s\nwant\n%s", out, want)
		}
	})

	t.Run("file が無ければ、何も並べない", func(t *testing.T) {
		// Arrange
		isolate(t)

		// Act
		out, err := runAccount(t, "", "list")

		// Assert
		if out != "" || err != nil {
			t.Errorf("list = %q, %v, want empty", out, err)
		}
	})
}

func TestAccountRemove(t *testing.T) {
	t.Run("名前の key を消し、provider の key が無くなれば provider ごと消す", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		save(t, path, config{"opencode-go": {"work": {Key: "key-work"}}})

		// Act
		_, err := runAccount(t, "", "remove", "opencode-go", "work")

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		if got := load(t, path); !reflect.DeepEqual(got, config{}) {
			t.Errorf("config = %+v, want empty", got)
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

func TestOpencodeKeys(t *testing.T) {
	t.Run("登録した key と環境変数の key を名前の順に並べ、同じ名前は環境変数の key を使う", func(t *testing.T) {
		// Arrange
		saved := map[string]account{"work": {Key: "key-saved"}, "personal": {Key: "key-personal"}}
		environ := []string{"OPENCODE_GO_API_KEY_WORK=key-env", "OPENCODE_GO_API_KEY_CI=key-ci"}

		// Act
		keys := opencodeKeys(saved, environ)

		// Assert
		want := []opencodego.Key{{Name: "ci", Value: "key-ci"}, {Name: "personal", Value: "key-personal"}, {Name: "work", Value: "key-env"}}
		if !reflect.DeepEqual(keys, want) {
			t.Errorf("opencodeKeys() = %+v, want %+v", keys, want)
		}
	})
}
