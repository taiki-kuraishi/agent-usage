package main

import (
	"testing"

	"github.com/taiki-kuraishi/agent-usage/internal/config"
)

func TestAccountList(t *testing.T) {
	t.Run("provider と名前の順に、dir と、key を出さずに登録済みとだけ並べる", func(t *testing.T) {
		// Arrange
		path := isolate(t)
		save(t, path, config.Accounts{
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
