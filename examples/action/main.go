// Action adds "Search Interfaces" to Rex's command palette, bound to
// Option-Cmd-K (or -key). The action asks for an item with Pick and opens a
// floating pane about it. It needs the rexsdk module (rexsdk install).
//
//	go build -o ~/bin/rex-action-example ./examples/action
//
// Then add it to init.lua, with its arguments if any, and run rex config reload:
//
//	local rexsdk = require("rexsdk")
//	rexsdk.app("~/bin/rex-action-example")
//	rexsdk.app({ "~/bin/rex-action-example", "-key", "alt+cmd+j" })  -- or this
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"

	rex "github.com/kazz187/rex-sdk-go"
)

func main() {
	key := flag.String("key", "alt+cmd+k", "shortcut for the action")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	c, err := rex.NewClient()
	if err != nil {
		log.Fatal(err)
	}
	app := rex.NewApp(c, "action-example")

	app.Action(rex.Action{
		Name:  "search_interfaces",
		Title: "Search Interfaces",
		Key:   *key,
		Handler: func(ctx context.Context, req rex.ActionRequest) error {
			it, err := c.Pick(ctx, rex.PickOptions{
				Title: "Search Interfaces",
				Items: []rex.PickItem{
					{ID: "user", Title: "UserRepository", Icon: "code"},
					{ID: "invoice", Title: "InvoiceService", Icon: "package"},
				},
			})
			if errors.Is(err, rex.ErrCancelled) {
				return nil
			}
			if err != nil {
				return err
			}
			_, err = c.OpenFloating(ctx, rex.FloatingOptions{
				SessionID: req.SessionID,
				Focus:     true,
				Layout: rex.Terminal(rex.TerminalOptions{
					// Pass values as arguments, never inside the script.
					Command:  []string{"sh", "-c", `printf 'Selected: %s\n' "$1"`, "sh", it.Title},
					KeepOpen: true,
				}),
			})
			return err
		},
	})

	// Rex started this process to list or run the actions.
	if ok, err := app.HandleAction(ctx); ok {
		if err != nil {
			fmt.Fprintln(os.Stderr, err) // shown in Rex
			os.Exit(1)
		}
		return
	}

	exe, _ := os.Executable()
	fmt.Fprintf(os.Stderr, "Rex runs this program. Add it to init.lua, and run rex config reload:\n\n    require(\"rexsdk\").app(%q)\n", exe)
	os.Exit(2)
}
