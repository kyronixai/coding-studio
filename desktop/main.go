package main

import (
	"embed"
	"log"
	"os"

	"github.com/kyronixai/coding-studio-desktop/internal/app"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	backendURL := os.Getenv("CODING_STUDIO_BACKEND_URL")
	if backendURL == "" {
		backendURL = "http://localhost:8080"
	}

	svc := app.NewStudioService(backendURL)

	wailsApp := application.New(application.Options{
		Name:        "Coding Studio",
		Description: "Kyronix-powered AI coding desktop IDE",
		Assets: application.AssetOptions{
			Handler: svc.AssetHandler(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	svc.SetApp(wailsApp)

	wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Coding Studio",
		Width:            1440,
		Height:           900,
		MinWidth:         960,
		MinHeight:        640,
		BackgroundColour: application.NewRGB(252, 252, 252),
		URL:              "/",
	})

	if err := wailsApp.Run(); err != nil {
		log.Fatal(err)
	}
}
