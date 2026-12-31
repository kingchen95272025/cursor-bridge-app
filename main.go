package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/kingchen95272025/cursor-bridge-app/internal/app"
)

func main() {
	a := app.New()
	// Before Run: a notification tap that launches the app arrives after Run
	// starts and reaches every registered handler.
	mygo.App.OnNotificationClick(a.HandleNotificationClick)
	mygo.App.WhenReady(func() {
		if err := a.Start(); err != nil {
			log.Printf("cursor-bridge-app: start: %v", err)
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
