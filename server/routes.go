package server

import (
	"NovaRushOptimiseServer/Internal/health"

	"github.com/gofiber/fiber/v2"
)

func SetupRoutes(app *fiber.App) {
	app.Get("/health", health.Health)
	app.Get("ready", health.Readiness)
}
