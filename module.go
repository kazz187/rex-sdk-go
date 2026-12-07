package rex

import (
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

//go:embed lua/rexsdk.lua
var luaModule string

// LuaModule returns the source of the rexsdk Lua module.
func LuaModule() string { return luaModule }

// ConfigDir returns the directory of Rex's init.lua on this machine: the
// directory of REX_CONFIG when it is set, else $XDG_CONFIG_HOME/rex,
// %AppData%\rex on Windows, or ~/.config/rex.
func ConfigDir() (string, error) {
	if p := os.Getenv("REX_CONFIG"); p != "" {
		return filepath.Dir(p), nil
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "rex"), nil
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("AppData"); d != "" {
			return filepath.Join(d, "rex"), nil
		}
		return "", errors.New("rex: %AppData% is not set")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "rex"), nil
}

// Install writes rexsdk.lua into dir, or ConfigDir when dir is empty, and
// returns its path. It doesn't edit init.lua: add require("rexsdk") there
// once, then run `rex config reload`.
//
// Native UI (Pick, Input, Confirm) and App actions need the module, because
// Rex only shows prompts for actions defined in its configuration. The module
// records the rex CLI found here, for programs that Rex runs for actions with
// a PATH that lacks it.
func Install(dir string) (string, error) {
	if dir == "" {
		var err error
		if dir, err = ConfigDir(); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	module := luaModule
	if c, err := NewClient(); err == nil {
		if bin, err := filepath.Abs(c.bin); err == nil {
			module = strings.Replace(module, `local rex_cli = ""`, "local rex_cli = "+luaString(bin), 1)
		}
	}
	path := filepath.Join(dir, "rexsdk.lua")
	return path, writeFileAtomic(path, []byte(module))
}

// luaString returns s as a Lua long string, which takes it literally.
func luaString(s string) string {
	eq := ""
	for strings.Contains(s+"]", "]"+eq+"]") {
		eq += "="
	}
	return "[" + eq + "[" + s + "]" + eq + "]"
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
