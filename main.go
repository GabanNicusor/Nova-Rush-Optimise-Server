package main

import (
	"NovaRushOptimiseServer/Internal/app"
	"NovaRushOptimiseServer/Internal/config"
	"NovaRushOptimiseServer/Internal/db"
	"NovaRushOptimiseServer/server"
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/compress"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/helmet"
	"github.com/gofiber/fiber/v2/middleware/limiter"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func main() {
	// Load config
	cfg, err := config.Load()
	if err != nil {
		fmt.Printf("config load error: %v\n", err)
		os.Exit(1)
	}

	// Setup zerolog
	level, _ := zerolog.ParseLevel(cfg.LogLevel)
	zerolog.SetGlobalLevel(level)
	log.Logger = log.Output(zerolog.ConsoleWriter{Out: os.Stdout, TimeFormat: time.RFC3339})

	// Initialize BadgerDB
	dbCfg := db.Config{
		DataDir:        filepath.Join("data", "badger"),
		SyncWrites:     true,
		MemTableSize:   256 << 20, // 256MB
		BlockCacheSize: 512 << 20, // 512MB
	}
	logger := log.With().Str("component", "db").Logger()
	dbf, err := db.New(dbCfg, &logger)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to initialize DB")
	}

	defer func(dbf *db.DB) {
		err := dbf.Close()
		if err != nil {
			log.Error().Err(err).Msg("Failed to close BadgerDB")
		}
	}(dbf)

	appCtx := app.NewApp(dbf)

	// Fiber app
	appCfg := fiber.New(fiber.Config{
		DisableStartupMessage: true,
		ReadTimeout:           cfg.ReadTimeout,
		WriteTimeout:          cfg.WriteTimeout,
		IdleTimeout:           cfg.IdleTimeout,
	})

	// Global middlewares
	appCfg.Use(helmet.New())
	appCfg.Use(cors.New())
	appCfg.Use(compress.New())
	appCfg.Use(limiter.New(limiter.Config{
		Max:        cfg.RateLimitReq,
		Expiration: cfg.RateLimitDur,
		LimitReached: func(c *fiber.Ctx) error {
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"error": "rate limit exceeded",
			})
		},
	}))

	appCfg.Use(func(c *fiber.Ctx) (err error) {
		defer func() {
			if r := recover(); r != nil {
				log.Error().Interface("panic", r).Msg("Recovered from panic")
				err = c.Status(500).SendString("Internal Server Error")
			}
		}()
		return c.Next()
	})

	api := appCfg.Group("/route")
	api.Post("/default", appCtx.RouteController.SolveSTPRoute)

	api.Post("/custom", appCtx.RouteController.SolveRouteByUserPreference)

	// Delegate other routes to server package
	server.SetupRoutes(appCfg)

	// Add a health check route for debugging
	appCfg.Get("/health", func(c *fiber.Ctx) error {
		return c.SendString("Server is up")
	})

	// Start server in goroutine
	serverErr := make(chan error, 1)
	go func() {
		log.Info().Msgf("Starting server on %s", cfg.Addr)
		if err := appCfg.Listen(cfg.Addr); err != nil {
			serverErr <- err
		}
	}()

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-quit:
		log.Info().Msgf("Received signal %s, shutting down", sig)
	case err := <-serverErr:
		log.Error().Err(err).Msg("Server error")
	}

	// Shutdown with timeout
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := appCfg.Shutdown(); err != nil {
		log.Error().Err(err).Msg("Failed to shutdown server")
	}
	log.Info().Msg("Shutdown complete")
	<-ctx.Done()
}
