package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestSave(t *testing.T) {
	t.Run("保存したアカウントをそのまま読み戻せ、file を 600・既にある dir も 700 にする", func(t *testing.T) {
		// Arrange
		path := filepath.Join(t.TempDir(), "agent-usage", "config.json")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		accounts := Accounts{"claude": {"work": {Dir: "/home/u/.claude-work"}}, "opencode-go": {"work": {Key: "key-work"}}}

		// Act
		err := accounts.Save(path)

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, accounts) {
			t.Errorf("Load() = %+v, want %+v", got, accounts)
		}
		if got := [2]os.FileMode{mode(t, path), mode(t, filepath.Dir(path))}; got != [2]os.FileMode{0o600, 0o700} {
			t.Errorf("file and dir mode = %o, want [600 700]", got)
		}
	})
}

func TestLoad(t *testing.T) {
	t.Run("file が無ければ、何も登録していないとして返す", func(t *testing.T) {
		// Arrange
		path := filepath.Join(t.TempDir(), "config.json")

		// Act
		accounts, err := Load(path)

		// Assert
		if err != nil || !reflect.DeepEqual(accounts, Accounts{}) {
			t.Errorf("Load() = %+v, %v, want empty", accounts, err)
		}
	})

	t.Run("壊れた file は、中身を出さずに直すか消すよう返す", func(t *testing.T) {
		// Arrange
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{"opencode-go": {"work": {"key": "key-secret"`), 0o600); err != nil {
			t.Fatal(err)
		}

		// Act
		_, err := Load(path)

		// Assert
		if got, want := err.Error(), "the account list in "+path+" is not valid; fix or delete it"; got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
	})
}
