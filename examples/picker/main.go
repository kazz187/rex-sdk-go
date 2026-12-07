// Picker shows Rex's searchable list in the connected Rex apps and prints
// what was chosen. It needs the rexsdk module (rexsdk install).
package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	rex "github.com/kazz187/rex-sdk-go"
)

func main() {
	c, err := rex.NewClient()
	if err != nil {
		log.Fatal(err)
	}
	it, err := c.Pick(context.Background(), rex.PickOptions{
		Title:       "Search Interfaces",
		Placeholder: "Search...",
		Items: []rex.PickItem{
			{ID: "user", Title: "UserRepository", Subtitle: "Go interface", Icon: "code"},
			{ID: "invoice", Title: "InvoiceService", Subtitle: "Protocol Buffers", Icon: "package"},
		},
	})
	if errors.Is(err, rex.ErrCancelled) {
		fmt.Println("cancelled")
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("picked", it.ID)
}
