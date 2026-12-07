// Action adds "Search Interfaces" to Rex's command palette, bound to
// Option-Cmd-K (or -key). The action asks for an item with Pick and opens a
// floating pane about it. It needs the rexsdk module (rexsdk install).
//
//	go build -o ~/bin/rex-action-example ./examples/action
//	rex-action-example install     # Rex runs the binary for each action
//	rex-action-example uninstall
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
	key := flag.String("key", "alt+cmd+k", "shortcut for the action, used by install")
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

	// Rex started this process to run an action.
	if ok, err := app.HandleAction(ctx); ok {
		if err != nil {
			fmt.Fprintln(os.Stderr, err) // shown in Rex
			os.Exit(1)
		}
		return
	}

	switch flag.Arg(0) {
	case "install":
		err = app.Install(ctx)
		if err == nil {
			log.Printf("installed: open the command palette and run Search Interfaces, or press %s", *key)
		}
	case "uninstall":
		err = app.Uninstall(ctx)
	default:
		fmt.Fprintln(os.Stderr, "usage: rex-action-example [-key KEY] install | uninstall")
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}
