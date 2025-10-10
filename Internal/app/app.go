package app

import (
	"NovaRushOptimiseServer/Internal/db"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/route/controller"
	"NovaRushOptimiseServer/Internal/route/service"
)

type App struct {
	DB              *db.DB
	RouteController *controller.RouteController
}

func NewApp(db *db.DB) *App {
	// --- Repository layer ---
	distanceRepo := repository.NewDistanceCacheRepository(db)

	// --- Service layer ---
	openRoute := service.NewOpenRouteService(distanceRepo)
	greedyTSP := service.NewGreedTSP(distanceRepo, openRoute)
	simAnnealing := service.NewSimulateAnnealingService(distanceRepo, openRoute)

	// --- Controller layer ---
	routeController := controller.NewRouteController(greedyTSP, simAnnealing, openRoute)

	return &App{
		DB:              db,
		RouteController: routeController,
	}
}
