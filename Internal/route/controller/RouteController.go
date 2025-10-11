package controller

import (
	"NovaRushOptimiseServer/Internal/route/service"
	"NovaRushOptimiseServer/Internal/routeCacheModels"

	"github.com/gofiber/fiber/v2"
)

type RouteController struct {
	g *service.GreedTSP
	s *service.SimulateAnnealingService
	o *service.RouteService
}

func NewRouteController(g *service.GreedTSP, s *service.SimulateAnnealingService, o *service.RouteService) *RouteController {
	return &RouteController{
		g: g,
		s: s,
		o: o,
	}
}

func (tsp *RouteController) SolveTSPRoute(ctx *fiber.Ctx) error {

	// Define request struct for JSON body
	type Request struct {
		Addresses       []routeCacheModels.Address `json:"addresses"`
		StartingAddress routeCacheModels.Address   `json:"startingAddress"`
		EndingAddress   *routeCacheModels.Address  `json:"endingAddress"`
	}

	var req Request
	if err := ctx.BodyParser(&req); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Invalid request body: " + err.Error(),
		})
	}

	allAddresses := req.Addresses
	startingAddress := req.StartingAddress
	endingAddress := req.EndingAddress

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

	route, err := tsp.solveTSP(allAddresses, startingAddress, endingAddress)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "Failed to compute TSP route: " + err.Error(),
		})
	}

	return ctx.Status(fiber.StatusOK).JSON(fiber.Map{
		"route": route,
	})
}

func (tsp *RouteController) solveTSP(allAddresses []routeCacheModels.Address, startingAddress routeCacheModels.Address, endAddress *routeCacheModels.Address) ([]routeCacheModels.Address, error) {

	// Step 1: Generate an initial solution using the Greedy Algorithm
	if len(allAddresses) >= 3 {
		initialSolution, _ := tsp.g.GreedyInitialSolution(allAddresses, startingAddress, endAddress)
		refinedSolution := tsp.s.SimulateAnnealing(initialSolution)
		return refinedSolution, nil
	}
	return allAddresses, nil
}
