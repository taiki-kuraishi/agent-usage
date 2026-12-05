package main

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

// config は provider ごと、名前ごとに登録したアカウント。
type config map[string]map[string]account

// account は登録した 1 つのアカウント。claude と codex は config の dir を、opencode-go は API key を持つ。
type account struct {
	Dir string `json:"dir,omitempty"`
	Key string `json:"key,omitempty"`
}

// dirs は provider に登録した dir を、名前の順に返す。
func (c config) dirs(provider string) []string {
	var dirs []string
	for _, name := range slices.Sorted(maps.Keys(c[provider])) {
		dirs = append(dirs, c[provider][name].Dir)
	}
	return dirs
}

// configPath は登録したアカウントを保存する file の path を返す。
// macOS でも os.UserConfigDir（~/Library/Application Support）を使わず、gh と同じく XDG_CONFIG_HOME か ~/.config に置き、どの OS でも同じ場所を探せばよいようにする
func configPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "agent-usage", "config.json"), nil
}

// loadConfig は path の file を読み、登録したアカウントを返す。
// 1. file が無ければ、何も登録していないとして返す
// 2. JSON として読めなければ、壊れているとして返す
func loadConfig(path string) (config, error) {
	b, err := os.ReadFile(path)

	// Step 1: file が無ければ、何も登録していないとして返す
	if errors.Is(err, fs.ErrNotExist) {
		return config{}, nil
	}
	if err != nil {
		return nil, err
	}

	// Step 2: JSON として読めなければ、壊れているとして返す
	var c config
	if json.Unmarshal(b, &c) != nil {
		// json の文には file の中身の文字が入り得るので、key を出さないよう捨てる
		return nil, fmt.Errorf("the account list in %s is not valid; fix or delete it", path)
	}
	if c == nil {
		c = config{}
	}
	return c, nil
}

// save は c を path に、本人だけが読める権限で書く。
// 途中で落ちても前の file が残るよう、同じ dir の一時 file に書いてから rename する
func (c config) save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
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
