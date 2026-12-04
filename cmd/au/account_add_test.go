package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/taiki-kuraishi/agent-usage/internal/config"
)

func TestAccountAdd(t *testing.T) {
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
