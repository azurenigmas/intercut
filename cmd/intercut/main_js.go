//go:build js && wasm

package main

import (
	"log"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ui/shell"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/azurenigmas/intercut/internal/ui/window"
	"github.com/egoist/mygo"
)

func main() {
	mygo.App.WhenReady(func() {
		roster, _ := shell.LoadRoster("")
		window.Open(window.Options{
			Theme:     theme.DefaultSettings(),
			Workspace: config.Default(),
			Roster:    roster,
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
