package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// Accounts は provider ごと、名前ごとに登録したアカウント。
type Accounts map[string]map[string]Account

// Account は登録した 1 つのアカウント。claude・codex・agy は config の dir を、opencode-go は API key を持つ。
type Account struct {
	Dir string `json:"dir,omitempty"`
	Key string `json:"key,omitempty"`
}

// Path は登録したアカウントを保存する file の path を返す。
// macOS でも os.UserConfigDir（~/Library/Application Support）を使わず、gh と同じく XDG_CONFIG_HOME か ~/.config に置き、どの OS でも同じ場所を探せばよいようにする
// 1. XDG_CONFIG_HOME があれば、その下を使う
// 2. 無ければ、~/.config の下を使う
func Path() (string, error) {
	// Step 1: XDG_CONFIG_HOME があれば、その下を使う
	dir := os.Getenv("XDG_CONFIG_HOME")

	// Step 2: 無ければ、~/.config の下を使う
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "agent-usage", "config.json"), nil
}

// Load は path の file を読み、登録したアカウントを返す。
// 1. file が無ければ、何も登録していないとして返す
// 2. JSON として読めなければ、壊れているとして返す
func Load(path string) (Accounts, error) {
	b, err := os.ReadFile(path)

	// Step 1: file が無ければ、何も登録していないとして返す
	if errors.Is(err, fs.ErrNotExist) {
		return Accounts{}, nil
	}
	if err != nil {
		return nil, err
	}

	// Step 2: JSON として読めなければ、壊れているとして返す
	var a Accounts
	if json.Unmarshal(b, &a) != nil {
		// json の文には file の中身の文字が入り得るので、key を出さないよう捨てる
		return nil, fmt.Errorf("the account list in %s is not valid; fix or delete it", path)
	}
	if a == nil {
		a = Accounts{}
	}
	return a, nil
}

// Save は a を path に、本人だけが読める権限で書く。
// 途中で落ちても前の file が残るよう、同じ dir の一時 file に書いてから rename する
// 1. JSON にする
// 2. dir を、本人だけが使える権限にして用意する
// 3. 同じ dir の一時 file に書いて同期し、rename で置き換える
func (a Accounts) Save(path string) error {
	// Step 1: JSON にする
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}

	// Step 2: dir を、本人だけが使える権限にして用意する
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}

	// Step 3: 同じ dir の一時 file に書いて同期し、rename で置き換える
	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Set は provider の name に account を登録し、同じ名前があれば置き換える。
// 1. provider のアカウントがまだ無ければ、入れ物を作る
// 2. name に account を入れる
func (a Accounts) Set(provider, name string, account Account) {
	// Step 1: provider のアカウントがまだ無ければ、入れ物を作る
	if a[provider] == nil {
		a[provider] = map[string]Account{}
	}

	// Step 2: name に account を入れる
	a[provider][name] = account
}

// Remove は provider の name を消し、登録されていたかを返す。
// 1. 登録されていなければ、false を返す
// 2. name を消し、provider のアカウントが無くなれば provider ごと消す
func (a Accounts) Remove(provider, name string) bool {
	// Step 1: 登録されていなければ、false を返す
	if _, ok := a[provider][name]; !ok {
		return false
	}

	// Step 2: name を消し、provider のアカウントが無くなれば provider ごと消す
	delete(a[provider], name)
	if len(a[provider]) == 0 {
		delete(a, provider)
	}
	return true
}

// Dirs は provider に登録した dir を、名前の順に返す。
func (a Accounts) Dirs(provider string) []string {
	var dirs []string
	for _, name := range slices.Sorted(maps.Keys(a[provider])) {
		dirs = append(dirs, a[provider][name].Dir)
	}
	return dirs
}

// Keys は provider に登録した API key を、名前から引ける形で返す。
func (a Accounts) Keys(provider string) map[string]string {
	keys := map[string]string{}
	for name, account := range a[provider] {
		keys[name] = account.Key
	}
	return keys
}
