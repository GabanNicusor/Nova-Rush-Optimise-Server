package service

import (
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"errors"
	"math"
	"math/rand"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

type SimulateAnnealingService struct {
	or *OpenRouteService
	rp *repository.DistanceCacheRepository
}

func NewSimulateAnnealingService(db *repository.DistanceCacheRepository, or *OpenRouteService) *SimulateAnnealingService {

	if db == nil {
		log.Fatal().Msg("Provided BadgerDB instance is nil")
	}
	return &SimulateAnnealingService{
		rp: db,
		or: or,
	}
}

var (
	InitialTemperature = 500.0
	CoolingRate        = 0.995
	MaxIterations      = 300.0
	StagnationLimit    = 30
)

func (r *SimulateAnnealingService) RefineSolution(initialTour []routeCacheModels.Address) []routeCacheModels.Address {
	distanceMatrix := r.precomputeDistanceMatrix(initialTour)
	temperature := InitialTemperature

	currentTour := initialTour
	bestTour := initialTour

	currentDistance := r.calculateTotalDistance(currentTour, distanceMatrix)
	bestDistance := currentDistance

	stagnationCounter := 0
	f := float64(len(initialTour))
	for temperature > 1 && stagnationCounter < StagnationLimit {
		for i := 0.0; i < math.Min(MaxIterations, f); i++ {
			newTour, _ := r.swapTwoCities(currentTour)
			newDistance := r.calculateTotalDistance(newTour, distanceMatrix)

			if acceptanceProbability(currentDistance, newDistance, temperature) > rand.Float64() {
				currentTour = newTour
				currentDistance = newDistance

				if currentDistance < bestDistance {
					bestTour = currentTour
					bestDistance = currentDistance
					stagnationCounter = 0 // Reset counter on improvement
				}
			}
		}

		temperature *= CoolingRate
		stagnationCounter++
	}
	return bestTour
}

func (r *SimulateAnnealingService) precomputeDistanceMatrix(addresses []routeCacheModels.Address) [][]float64 {
	size := len(addresses)
	distanceMatrix := make([][]float64, size)
	for i := range distanceMatrix {
		distanceMatrix[i] = make([]float64, size)
	}

	var wg sync.WaitGroup

	for i := 0; i < size; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < size; j++ {
				if i == j {
					distanceMatrix[i][j] = 0.0
					continue
				}

				// 1. Try direct cache
				if dc, err := r.rp.GetDistanceCache(addresses[i], addresses[j]); err == nil {
					distanceMatrix[i][j] = dc.Distance
					continue
				}

				// 2. Try reverse cache
				if revDc, err := r.rp.GetDistanceCache(addresses[j], addresses[i]); err == nil {
					distanceMatrix[i][j] = revDc.Distance
					continue
				}
				// Save to cache
				dc := entity.DistanceCache{
					FromAddress: addresses[i],
					ToAddress:   addresses[j],
					Distance:    0.0,
				}

				if err := r.rp.SaveDistanceCache(dc); err != nil {
					log.Error().Err(err).Msg("Failed to save distance cache")
				}

			}
		}(i)
	}

	wg.Wait()
	return distanceMatrix
}

func (r *SimulateAnnealingService) calculateTotalDistance(tour []routeCacheModels.Address, distanceMatrix [][]float64) float64 {
	var totalDistance float64
	for i := 0; i < len(tour)-1; i++ {
		totalDistance += distanceMatrix[i][i+1]
	}
	return totalDistance
}

func acceptanceProbability(currentDistance float64, newDistance float64, temperature float64) float64 {
	if newDistance < currentDistance {
		return 1.0
	}
	return math.Exp((currentDistance - newDistance) / temperature)
}

func (r *SimulateAnnealingService) swapTwoCities(tour []routeCacheModels.Address) ([]routeCacheModels.Address, error) {
	if len(tour) < 3 {
		return nil, errors.New("tour size must be at least 3 to perform swaps")
	}
	// Seed random number generator (do this once, e.g., in main or init)
	rand.Seed(time.Now().UnixNano())

	index1 := 1 + rand.Intn(len(tour)-2) // Random index [1, len(tour)-2)
	index2 := 1 + rand.Intn(len(tour)-2)
	for index1 == index2 { // Mimic do-while loop
		index2 = 1 + rand.Intn(len(tour)-2)
	}

	// Swap addresses
	tour[index1], tour[index2] = tour[index2], tour[index1]
	return tour, nil
}
