package main

import (
	"reflect"
	"testing"

	"github.com/taiki-kuraishi/agent-usage/internal/config"
)

func TestAccountRemove(t *testing.T) {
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
