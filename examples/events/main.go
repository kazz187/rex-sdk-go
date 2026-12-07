// Events prints Rex events as they happen, with typed handlers for a few.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"

	rex "github.com/kazz187/rex-sdk-go"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	c, err := rex.NewClient()
	if err != nil {
		log.Fatal(err)
	}
	app := rex.NewApp(c, "events-example")

	rex.On(app, func(ctx context.Context, e rex.ProgramStatusChangedEvent) error {
		if e.Status.State == rex.StateBlocked {
			log.Printf("%s needs attention: %s", e.BlockID, e.Status.Message)
		}
		return nil
	})
	rex.On(app, func(ctx context.Context, e rex.ProcessExitedEvent) error {
		log.Printf("%s exited with %d", e.BlockID, e.ExitCode)
		return nil
	})
	app.OnEvent(func(ctx context.Context, e rex.Event) error {
		i := e.Info()
		log.Printf("%-32s session=%s block=%s %s", i.Name, i.SessionID, i.BlockID, i.Payload)
		return nil
	})

	if err := app.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
