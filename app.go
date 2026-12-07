package rex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
)

// Action is a command palette entry, and optionally a key, that runs a Go
// function.
type Action struct {
	Name        string // lowercase letters, digits, and underscores; unique on the server
	Title       string // shown in the command palette
	Description string
	Category    string // palette group; defaults to the app's name
	Key         string // optional shortcut, such as "alt+cmd+k"; skipped when init.lua binds the key
	Handler     func(ctx context.Context, req ActionRequest) error
}

// ActionRequest says where an action was run.
type ActionRequest struct {
	Action    string
	SessionID string // the session the action applies to
	BlockID   string // usually the focused block
	ClientID  string // the client, such as a Rex app, that ran the action
	Origin    string // key, palette, cli, or api
	Args      json.RawMessage
}

// App adds a program's actions to Rex and runs their handlers, and runs
// event handlers.
//
// Install lists the actions once, in rexsdk_apps/<name>.lua next to Rex's
// init.lua, and reloads Rex's configuration; they stay until Uninstall. Each
// time someone runs one, Rex starts the program (Command) on the server's
// machine with the request in its environment and waits for it to exit. The
// program calls HandleAction first thing, which runs the handler. Handlers
// may call any Client method, including Pick and Input. A handler's error,
// written to stderr with a non-zero exit, is the action's error in Rex.
//
// Actions need the rexsdk Lua module (see the package Install).
type App struct {
	Client *Client
	Name   string // lowercase letters, digits, '-', and '_'

	// Command is what Rex runs for an action. Empty means this program's
	// executable, which must stay where it is: install a built binary, not
	// one from go run.
	Command []string
	// ConfigDir is where init.lua and the rexsdk module live. Empty means
	// ConfigDir().
	ConfigDir string
	// OnError receives event handler errors and panics. Nil logs them.
	OnError func(error)

	handlers []func(context.Context, Event) error
	actions  map[string]Action
}

// NewApp returns an App named name. The name names the file that lists its
// actions, so it must be unique among the programs that use rex-sdk-go.
func NewApp(c *Client, name string) *App {
	return &App{Client: c, Name: name, actions: map[string]Action{}}
}

// OnEvent registers a handler for every event. Register handlers before Run.
func (a *App) OnEvent(h func(ctx context.Context, e Event) error) {
	a.handlers = append(a.handlers, h)
}

// On registers a handler for events of type T, such as ProcessExitedEvent.
func On[T Event](a *App, h func(ctx context.Context, e T) error) {
	a.OnEvent(func(ctx context.Context, e Event) error {
		if t, ok := e.(T); ok {
			return h(ctx, t)
		}
		return nil
	})
}

var actionNameRE = regexp.MustCompile(`^[a-z0-9_]+$`)

// Action registers an action. It panics on an invalid or duplicate name or a
// missing title or handler.
func (a *App) Action(act Action) {
	switch {
	case !actionNameRE.MatchString(act.Name) || strings.HasPrefix(act.Name, "rexsdk_"):
		panic(fmt.Sprintf("rex: invalid action name %q", act.Name))
	case act.Title == "" || act.Handler == nil:
		panic(fmt.Sprintf("rex: action %q needs a Title and a Handler", act.Name))
	}
	if a.actions == nil {
		a.actions = map[string]Action{}
	}
	if _, dup := a.actions[act.Name]; dup {
		panic(fmt.Sprintf("rex: action %q registered twice", act.Name))
	}
	a.actions[act.Name] = act
}

// The rexsdk module runs a program for an action with these variables set:
// the request, the address of the server that runs the action, and the rex
// CLI recorded by Install. NewClient defaults to the last two.
const (
	actionEnv = "REXSDK_ACTION"
	serverEnv = "REXSDK_SERVER"
	rexEnv    = "REXSDK_REX"
)

// HandleAction runs the handler of the action that Rex started this process
// for, and reports true. It reports false, and does nothing, when Rex didn't
// start the process for an action. Call it before anything else in main:
//
//	if ok, err := app.HandleAction(ctx); ok {
//		if err != nil {
//			fmt.Fprintln(os.Stderr, err) // shown in Rex
//			os.Exit(1)
//		}
//		return
//	}
func (a *App) HandleAction(ctx context.Context) (bool, error) {
	data, ok := os.LookupEnv(actionEnv)
	if !ok {
		return false, nil
	}
	os.Unsetenv(actionEnv) // not for the handler's own child processes
	var req struct {
		Action string          `json:"action"`
		Args   json.RawMessage `json:"args"`
		Ctx    struct {
			SessionID string `json:"session_id"`
			BlockID   string `json:"block_id"`
			ClientID  string `json:"client_id"`
			Origin    string `json:"origin"`
		} `json:"ctx"`
	}
	if err := json.Unmarshal([]byte(data), &req); err != nil {
		return true, fmt.Errorf("rex: decoding the action request: %w", err)
	}
	act, ok := a.actions[req.Action]
	if !ok {
		return true, fmt.Errorf("rex: %s has no action %q; install it again", a.Name, req.Action)
	}
	if s := string(req.Args); s == "[]" || s == "null" { // Lua can't tell {} from []
		req.Args = nil
	}
	return true, safely(func() error {
		return act.Handler(ctx, ActionRequest{
			Action:    req.Action,
			SessionID: req.Ctx.SessionID,
			BlockID:   req.Ctx.BlockID,
			ClientID:  req.Ctx.ClientID,
			Origin:    req.Ctx.Origin,
			Args:      req.Args,
		})
	})
}

var appNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

type registryAction struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category"`
	Key         string `json:"key,omitempty"`
}

type registry struct {
	Name    string           `json:"name"`
	Command []string         `json:"command"`
	Rex     string           `json:"rex,omitempty"`
	Actions []registryAction `json:"actions"`
}

// Install lists the App's actions in Rex, so they appear in the command
// palette, and their keys are bound, until Uninstall. It reloads Rex's
// configuration only when the list changed, and must run on the server's
// machine. Run it again after changing the actions or moving the program.
func (a *App) Install(ctx context.Context) error {
	if !appNameRE.MatchString(a.Name) {
		return fmt.Errorf("rex: invalid app name %q", a.Name)
	}
	if len(a.actions) == 0 {
		return errors.New("rex: the app has no actions")
	}
	command := a.Command
	if len(command) == 0 {
		exe, err := executable()
		if err != nil {
			return err
		}
		command = []string{exe}
	}
	path, err := a.registryPath()
	if err != nil {
		return err
	}
	existing, err := a.serverActions(ctx)
	if err != nil {
		return err
	}
	if _, ok := existing["rexsdk_prompt"]; !ok {
		return ErrModuleNotInstalled
	}

	old, _ := os.ReadFile(path)
	owned := map[string]bool{}
	if r, err := readRegistry(old); err == nil {
		for _, act := range r.Actions {
			owned[act.Name] = true
		}
	}
	reg := registry{Name: a.Name, Command: command}
	if bin, err := filepath.Abs(a.Client.bin); err == nil {
		reg.Rex = bin // for programs that don't find rex in PATH
	}
	for _, act := range a.actions {
		if s, ok := existing[act.Name]; ok && !owned[act.Name] {
			return fmt.Errorf("rex: action %q is already defined at %s", act.Name, s.Source)
		}
		cat := act.Category
		if cat == "" {
			cat = a.Name
		}
		reg.Actions = append(reg.Actions, registryAction{act.Name, act.Title, act.Description, cat, act.Key})
	}
	sort.Slice(reg.Actions, func(i, j int) bool { return reg.Actions[i].Name < reg.Actions[j].Name })
	data, err := registryModule(reg)
	if err != nil {
		return err
	}

	loaded := func(m map[string]serverAction) bool {
		for _, act := range a.actions {
			if s, ok := m[act.Name]; !ok || s.Title != act.Title {
				return false
			}
		}
		return true
	}
	if bytes.Equal(old, data) && loaded(existing) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := writeFileAtomic(path, data); err != nil {
		return err
	}
	if err := a.reload(ctx); err != nil {
		return err
	}
	if now, err := a.serverActions(ctx); err != nil || !loaded(now) {
		if old != nil {
			writeFileAtomic(path, old)
		} else {
			os.Remove(path)
		}
		a.reload(ctx)
		if err == nil {
			err = fmt.Errorf("rex: the server didn't load the actions in %s; it must run on this machine and read its configuration from %s", path, filepath.Dir(filepath.Dir(path)))
		}
		return err
	}
	return nil
}

// Uninstall removes the App's actions and keys from Rex.
func (a *App) Uninstall(ctx context.Context) error {
	path, err := a.registryPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return a.reload(ctx)
}

// Run runs the event handlers until ctx is cancelled, and then returns nil.
//
// Handlers run one at a time, in event order, in registration order. A slow
// handler delays later events but loses none; start a goroutine for long
// work. Errors and panics go to OnError.
func (a *App) Run(ctx context.Context) error {
	if len(a.handlers) == 0 {
		return errors.New("rex: the app has no event handlers")
	}
	sub, err := a.Client.Subscribe(ctx, SubscribeOptions{})
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	for ev := range sub.Events() {
		for _, h := range a.handlers {
			if err := safely(func() error { return h(ctx, ev) }); err != nil {
				a.reportError(err)
			}
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return sub.Err()
}

func (a *App) reportError(err error) {
	if a.OnError != nil {
		a.OnError(err)
		return
	}
	log.Printf("%s: %v", a.Name, err)
}

// safely runs f, turning a panic into an error.
func safely(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("rex: handler panicked: %v\n%s", r, debug.Stack())
		}
	}()
	return f()
}

func (a *App) registryPath() (string, error) {
	if !appNameRE.MatchString(a.Name) {
		return "", fmt.Errorf("rex: invalid app name %q", a.Name)
	}
	dir := a.ConfigDir
	if dir == "" {
		var err error
		if dir, err = ConfigDir(); err != nil {
			return "", err
		}
	}
	return filepath.Join(dir, "rexsdk_apps", a.Name+".lua"), nil
}

func (a *App) reload(ctx context.Context) error {
	if err := a.Client.Call(ctx, "server.config_reload", nil, nil); err != nil {
		return fmt.Errorf("rex: reloading the configuration: %w", err)
	}
	return nil
}

// executable returns this program's path, refusing go run's temporary
// binaries, which are gone by the time Rex runs an action.
func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	if strings.Contains(exe, string(filepath.Separator)+"go-build") {
		return "", fmt.Errorf("rex: %s is a temporary go run binary; install a built one (go build or go install), or set App.Command", exe)
	}
	return exe, nil
}

type serverAction struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Source string `json:"source"`
}

func (a *App) serverActions(ctx context.Context) (map[string]serverAction, error) {
	out, err := a.Client.run(ctx, nil, "actions", "--json")
	if err != nil {
		return nil, err
	}
	var res struct{ Actions []serverAction }
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, fmt.Errorf("rex: decoding actions: %w", err)
	}
	m := make(map[string]serverAction, len(res.Actions))
	for _, s := range res.Actions {
		m[s.Name] = s
	}
	return m, nil
}

// registryModule returns a Lua module that returns r. r travels as JSON in a
// long string, so nothing in it is ever run as Lua.
func registryModule(r registry) ([]byte, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	eq := ""
	for bytes.Contains(data, []byte("]"+eq+"]")) {
		eq += "="
	}
	return fmt.Appendf(nil, "-- Written by rex-sdk-go for %s. Do not edit; uninstall the app to remove it.\nreturn rex.json.decode([%s[\n%s\n]%s])\n", r.Name, eq, data, eq), nil
}

func readRegistry(module []byte) (registry, error) {
	var r registry
	i, j := bytes.IndexByte(module, '{'), bytes.LastIndexByte(module, '}')
	if i < 0 || j < i {
		return r, errors.New("rex: no registry in module")
	}
	err := json.Unmarshal(module[i:j+1], &r)
	return r, err
}
