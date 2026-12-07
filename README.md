# rex-sdk-go

An unofficial Go SDK for [Superlogical Rex](https://www.superlogical.com/rex).
Show Rex's native pickers and prompts, add command palette actions and keys
that run Go functions, build workspaces, react to events, and report Program
Status, all from Go, without writing Lua.

Not affiliated with Superlogical. Tested with rex 1.0.2-snapshot.3043 (API revision 37).

## Setup

```sh
go get github.com/kazz187/rex-sdk-go
```

The `rex` CLI must be on `PATH`. Native UI and actions also need a small Lua
module in Rex's config, because Rex only shows prompts for actions its config
defines:

```sh
go run github.com/kazz187/rex-sdk-go/cmd/rexsdk@latest install   # writes ~/.config/rex/rexsdk.lua
echo 'require("rexsdk")' >> ~/.config/rex/init.lua
rex config reload
```

## Native UI

```go
c, _ := rex.NewClient()

it, err := c.Pick(ctx, rex.PickOptions{
	Title: "Search Interfaces",
	Items: []rex.PickItem{
		{ID: "user", Title: "UserRepository", Subtitle: "Go interface", Icon: "code"},
		{ID: "invoice", Title: "InvoiceService", Subtitle: "Protocol Buffers"},
	},
})
if errors.Is(err, rex.ErrCancelled) { /* closed by the user */ }

name, err := c.Input(ctx, rex.InputOptions{Title: "Workspace name"})
ok, err := c.Confirm(ctx, rex.ConfirmOptions{Title: "Apply migration?"})
```

Prompts appear in the command palette of every connected Rex app; the first
answer wins. A prompt that gets no answer returns a `*rex.PromptError`
(`cancelled`, `timeout`, `no_client`, `busy`, ...). Cancelling `ctx` closes it.

## Actions

An `App` adds actions to the command palette, and optionally binds a key. A
line in init.lua adds the program; from then on Rex runs it to list the actions
each time it loads its configuration, and again for each action, where
`HandleAction` runs the handler. The program doesn't keep running.

```go
app := rex.NewApp(c, "interfaces")
app.Action(rex.Action{
	Name:  "search_interfaces",
	Title: "Search Interfaces",
	Key:   "alt+cmd+k",
	Handler: func(ctx context.Context, req rex.ActionRequest) error {
		it, err := c.Pick(ctx, rex.PickOptions{ /* ... */ })
		if err != nil {
			return err
		}
		_, err = c.OpenFloating(ctx, rex.FloatingOptions{
			SessionID: req.SessionID,
			Layout:    rex.Terminal(rex.TerminalOptions{Command: []string{"viewer", it.ID}}),
		})
		return err
	},
})

// First thing in main: Rex started this process to list or run the actions.
if ok, err := app.HandleAction(ctx); ok {
	if err != nil {
		fmt.Fprintln(os.Stderr, err) // shown in Rex
		os.Exit(1)
	}
	return
}
```

```lua
-- init.lua
local rexsdk = require("rexsdk")
rexsdk.app("~/go/bin/interfaces")                     -- a built binary, not go run
rexsdk.app({ "~/go/bin/tool", "--profile", "work" })  -- with arguments
```

Run `rex config reload` after adding a line or changing a program's actions.
An action's key is skipped when init.lua binds it above the line; below it,
`rex.bind` and `rex.unbind` work on the actions by name. When a program's
actions are missing, `rex config check` says why.

## Events

```go
rex.On(app, func(ctx context.Context, e rex.ProgramStatusChangedEvent) error {
	if e.Status.State == rex.StateBlocked {
		log.Printf("%s needs attention: %s", e.BlockID, e.Status.Message)
	}
	return nil
})
rex.On(app, func(ctx context.Context, e rex.ProcessExitedEvent) error { /* ... */ return nil })
app.OnEvent(func(ctx context.Context, e rex.Event) error { /* every event */ return nil })
```

Or read a channel:

```go
sub, err := c.Subscribe(ctx, rex.SubscribeOptions{SessionID: id}) // empty: the whole server
for ev := range sub.Events() {
	switch e := ev.(type) {
	case rex.ProcessExitedEvent:
		fmt.Println(e.BlockID, e.ExitCode)
	}
}
```

`app.Run` runs the handlers one at a time in event order until `ctx` ends.
Errors and panics in handlers go to `app.OnError`.

## Workspace

```go
s, _ := c.CreateSession(ctx, rex.SessionOptions{
	Label:  "dev",
	Layout: rex.HSplit(0.6, rex.Terminal(rex.TerminalOptions{Dir: dir}), rex.Terminal(rex.TerminalOptions{Command: []string{"top"}})),
})
c.Split(ctx, rex.SplitOptions{SessionID: s.SessionID, AnchorID: s.BlockIDs[0], Direction: rex.Vertical})
c.SendText(ctx, s.SessionID, s.BlockIDs[0], "make test\r")
out, _ := c.Capture(ctx, s.SessionID, s.BlockIDs[0])
```

Anything else in the server API is one call away (`rex api list` lists it):

```go
err := c.Call(ctx, "session.move_block", map[string]any{"session_id": id, "block_id": b, "anchor_block_id": a}, nil)
err = c.Eval(ctx, `return rex.session.view{ session_id = rex.args.id }`, map[string]string{"id": id}, &view)
err = c.Invoke(ctx, "my_init_lua_action", args, &result)
```

## Program Status

```go
r := rex.NewStatusReporter(os.Stdout)
r.Report(rex.ProgramStatus{ID: "migration", State: rex.StateWorking, App: "schema", Progress: 40, Message: "Applying"})
r.Report(rex.ProgramStatus{ID: "migration/review", State: rex.StateBlocked, Kind: rex.KindPermission})
r.Clear("migration")
```

In a TUI, write `ProgramStatus.Sequence()` through the framework instead.

## Remote hosts

`rex.NewClient(rex.WithServer("devbox"))` works like `rex -S devbox`: calls,
events, and prompts go to that host. A program with actions goes in the
server's init.lua, on the server's machine: Rex runs it there.

## How it works and limitations

- Every call runs the `rex` CLI (`rex api call`, `rex events --json`, `rex do`),
  which is Rex's documented interface. Rex's wire protocol is not.
- Each time Rex loads its configuration, `rexsdk.app` runs the program with
  `REXSDK_DESCRIBE` set, for at most 5 seconds. `HandleAction` writes the
  actions as a Lua module in the user's cache directory (`rex-sdk-go/`) and
  prints its path, and `rexsdk.lua` requires it. Rex apps fetch the keymap
  again only when the configuration hash changes, and the hash covers required
  modules, so changed actions reach them on reload.
- Running an action makes Rex start the program on the server's machine with
  the request in `REXSDK_ACTION` and the server's address in `REXSDK_SERVER`,
  which `NewClient` uses by default, and wait for it. `rexsdk install` records
  the rex CLI it finds, which actions pass in `REXSDK_REX`, for servers whose
  PATH lacks it. rex-sdk-go only sets `REXSDK_` variables and leaves Rex's own
  `REX_` ones alone. Rex keeps handling other actions meanwhile, so the
  handler's own prompts work. A non-zero exit fails the action with the
  program's stderr. A handler can't return a value to Rex.
- Rex doesn't replay events. After a reconnect a subscription delivers
  `StreamRestartedEvent`; refresh any state you keep.
- `Eval` scripts run in the CLI, on this machine, and can't show prompts.

## Tests

```sh
go test ./...                                          # no Rex needed
REXSDK_INTEGRATION=1 go test -run TestIntegration .    # starts a private Rex server
```

## License

MIT. See [LICENSE](LICENSE).
