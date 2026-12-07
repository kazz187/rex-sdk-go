// Workspace creates a session with an editor, a log pane below it, and a
// floating shell. Remove it with: rex kill SESSION
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	rex "github.com/kazz187/rex-sdk-go"
)

func main() {
	ctx := context.Background()
	c, err := rex.NewClient()
	if err != nil {
		log.Fatal(err)
	}
	dir, _ := os.Getwd()

	s, err := c.CreateSession(ctx, rex.SessionOptions{
		Label:       "rexsdk-demo",
		WindowLabel: "dev",
		Layout: rex.VSplit(0.7,
			rex.Terminal(rex.TerminalOptions{Dir: dir, Label: "editor"}),
			rex.Terminal(rex.TerminalOptions{Dir: dir, Label: "logs", Command: []string{"top"}}),
		),
	})
	if err != nil {
		log.Fatal(err)
	}
	if _, err := c.OpenFloating(ctx, rex.FloatingOptions{
		SessionID: s.SessionID,
		Bounds:    [4]float64{0.55, 0.05, 0.4, 0.4},
		Layout:    rex.Terminal(rex.TerminalOptions{Dir: dir, Label: "scratch"}),
	}); err != nil {
		log.Fatal(err)
	}
	fmt.Println("created", s.SessionID)
}
