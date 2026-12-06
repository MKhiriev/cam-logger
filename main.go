package main

import (
	"log"

	"fyne.io/fyne/v2/app"

	"github.com/rasul/cam-logger/internal/ui"
)

func main() {
	a := app.NewWithID("com.rasul.camlogger")
	if err := ui.Start(a); err != nil {
		log.Fatalf("start cam-logger: %v", err)
	}
	a.Run()
}
