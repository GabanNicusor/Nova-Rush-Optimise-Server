package controller

import (
	"NovaRushOptimiseServer/Internal/enums"
	"NovaRushOptimiseServer/Internal/route/service"
	"NovaRushOptimiseServer/Internal/routeCacheModels"

	"github.com/gofiber/fiber/v2"
)

type RouteController struct {
	g   *service.GreedTSP
	s   *service.SimulateAnnealingService
	o   *service.RouteService
	oup *service.OptimiseByUserPreference
}

func NewRouteController(g *service.GreedTSP, s *service.SimulateAnnealingService, o *service.RouteService, oup *service.OptimiseByUserPreference) *RouteController {
	return &RouteController{
		g:   g,
		s:   s,
		o:   o,
		oup: oup,
	}
}

func (tsp *RouteController) SolveSTPRoute(ctx *fiber.Ctx) error {

	// Define request struct for JSON body
	type Request struct {
		Addresses       []routeCacheModels.Address `json:"addresses"`
		StartingAddress routeCacheModels.Address   `json:"startingAddress"`
	}

	var req Request
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body: " + err.Error(),
		})
	}

	allAddresses := req.Addresses
	startingAddress := req.StartingAddress

	if len(allAddresses) == 0 {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Addresses list cannot be empty",
		})
	}

	// Validate startingAddress is in allAddresses
	found := false
	for _, addr := range allAddresses {
		if addr.Latitude == startingAddress.Latitude && addr.Longitude == startingAddress.Longitude {
			found = true
			break
		}
	}
	if !found {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "startingAddress must be in addresses list",
		})
	}

	route, err := tsp.solveTSP(allAddresses, startingAddress)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to compute TSP route: " + err.Error(),
		})
	}

	return ctx.Status(fiber.StatusOK).JSON(fiber.Map{
		"route": route,
	})
}

func (tsp *RouteController) SolveRouteByUserPreference(ctx *fiber.Ctx) error {
	type Request struct {
		BaseAddresses []routeCacheModels.Address `json:"base_addresses"`
		NewRoute      []routeCacheModels.Address `json:"new_route"`
		OptimiseType  enums.OptimiseType         `json:"optimise_type"`
	}
	var req Request
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body: " + err.Error(),
		})
	}

	baseAddresses := req.BaseAddresses
	newRoute := req.NewRoute
	optimiseType := req.OptimiseType

	if len(baseAddresses) == 0 {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "BaseAddresses list cannot be empty",
		})
	}

	route, err := tsp.solveByPreference(optimiseType, baseAddresses, newRoute)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to optimise route by user preference: " + err.Error(),
		})
	}

	return ctx.Status(fiber.StatusOK).JSON(fiber.Map{
		"route": route,
	})
}

func (tsp *RouteController) solveTSP(allAddresses []routeCacheModels.Address, startingAddress routeCacheModels.Address) ([]routeCacheModels.Address, error) {

	// Step 1: Generate an initial solution using the Greedy Algorithm
	if len(allAddresses) >= 3 {
		initialSolution, _ := tsp.g.GreedyInitialSolution(allAddresses, startingAddress)
		refinedSolution := tsp.s.SimulateAnnealing(initialSolution)
		return refinedSolution, nil
	}
	return allAddresses, nil
}

func (tsp *RouteController) solveByPreference(optimiseType enums.OptimiseType, baseAddresses, newRoute []routeCacheModels.Address) ([]routeCacheModels.Address, error) {

	return tsp.oup.OptimiseRouteByUserPreference(optimiseType, baseAddresses, newRoute), nil
}
