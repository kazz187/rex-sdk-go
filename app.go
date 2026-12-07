package rex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
// A line in Rex's init.lua adds the program's actions:
//
//	require("rexsdk").app("/path/to/program")
//
// Each time Rex loads its configuration, it runs the program once to list the
// actions. Each time someone runs one, Rex runs the program again, with the
// request in its environment, on the server's machine, and waits for it to
// exit. The program calls HandleAction first thing, which does both. Handlers
// may call any Client method, including Pick and Input. A handler's error,
// written to stderr with a non-zero exit, is the action's error in Rex.
//
// Actions need the rexsdk Lua module (see the package Install).
type App struct {
	Client *Client
	Name   string // the default Category, and the prefix of errors in Rex

	// OnError receives event handler errors and panics. Nil logs them.
	OnError func(error)

	handlers []func(context.Context, Event) error
	actions  map[string]Action
}

// NewApp returns an App named name, such as "interfaces": lowercase letters,
// digits, '-', and '_'.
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
// CLI recorded by Install. NewClient defaults to the last two. It sets
// describeEnv instead to list the program's actions.
const (
	actionEnv   = "REXSDK_ACTION"
	serverEnv   = "REXSDK_SERVER"
	rexEnv      = "REXSDK_REX"
	describeEnv = "REXSDK_DESCRIBE"
)

// HandleAction does what Rex started this process for, and reports true: it
// runs the handler of an action, or lists the actions for Rex. It reports
// false, and does nothing, when Rex didn't start the process. Call it before
// anything else in main, because Rex runs the program each time it loads its
// configuration:
//
//	if ok, err := app.HandleAction(ctx); ok {
//		if err != nil {
//			fmt.Fprintln(os.Stderr, err) // shown in Rex
//			os.Exit(1)
//		}
//		return
//	}
func (a *App) HandleAction(ctx context.Context) (bool, error) {
	if _, ok := os.LookupEnv(describeEnv); ok {
		os.Unsetenv(describeEnv)
		return true, a.describe(os.Stdout)
	}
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
		return true, fmt.Errorf("rex: %s has no action %q; run rex config reload", a.Name, req.Action)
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
	Actions []registryAction `json:"actions"`
}

// moduleMarker starts the line that gives the rexsdk module the path of the
// module that lists the actions. Anything else the program prints is ignored.
const moduleMarker = "rexsdk-module: "

// userCacheDir is os.UserCacheDir, replaced in tests.
var userCacheDir = os.UserCacheDir

// describe writes the App's actions as a Lua module in the user's cache
// directory, and prints its path to w for the rexsdk module, which requires
// it. A file, not the output, carries them because Rex's configuration hash
// covers the modules that init.lua requires, and Rex apps fetch the keymap
// again only when the hash changes.
func (a *App) describe(w io.Writer) error {
	if !appNameRE.MatchString(a.Name) {
		return fmt.Errorf("rex: invalid app name %q", a.Name)
	}
	if len(a.actions) == 0 {
		return errors.New("rex: the app has no actions")
	}
	reg := registry{Name: a.Name}
	for _, act := range a.actions {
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
	dir, err := userCacheDir()
	if err != nil {
		return err
	}
	// One file for each init.lua line, which gives the program its arguments.
	sum := sha256.Sum256([]byte(strings.Join(os.Args, "\x00")))
	path := filepath.Join(dir, "rex-sdk-go", fmt.Sprintf("%s-%x.lua", a.Name, sum[:8]))
	if strings.ContainsAny(path, "?;\r\n") { // the module loads it as a package.path template
		return fmt.Errorf("rex: can't list the actions in %q", path)
	}
	if old, err := os.ReadFile(path); err != nil || !bytes.Equal(old, data) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := writeFileAtomic(path, data); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(w, "%s%s\n", moduleMarker, path)
	return err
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

// registryModule returns a Lua module that returns r. r travels as JSON in a
// long string, so nothing in it is ever run as Lua.
func registryModule(r registry) ([]byte, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, "-- Written by rex-sdk-go for %s each time Rex loads its configuration. Do not edit.\nreturn rex.json.decode(%s)\n", r.Name, luaString("\n"+string(data)+"\n")), nil
}
