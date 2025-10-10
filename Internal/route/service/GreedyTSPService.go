package service

import (
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"fmt"
	"sync"

	"github.com/rs/zerolog/log"
)

type GreedTSP struct {
	or *OpenRouteService
	rp *repository.DistanceCacheRepository
	mu sync.RWMutex
}

func NewGreedTSP(db *repository.DistanceCacheRepository, or *OpenRouteService) *GreedTSP {
	return &GreedTSP{
		rp: db,
		or: or,
	}
}

var distanceCache = make(map[routeCacheModels.Address]map[routeCacheModels.Address]float64)

func (r *GreedTSP) GetInitialSolution(addresses []routeCacheModels.Address, startingAddress routeCacheModels.Address) ([]routeCacheModels.Address, error) {

	// Populate distance cache in memory
	err := r.precomputeDistanceCache(addresses)

	if err != nil {
		return []routeCacheModels.Address{}, err
	}

	// Use a greedy TSP approach
	var tour []routeCacheModels.Address
	unvisited := make(map[routeCacheModels.Address]struct{})

	for _, addr := range addresses {
		unvisited[addr] = struct{}{}
	}
	delete(unvisited, startingAddress)

	current := startingAddress

	tour = append(tour, current)

	for len(unvisited) > 0 {
		nearest, _ := r.findNearest(current, unvisited)
		tour = append(tour, nearest)
		delete(unvisited, nearest)
		current = nearest
	}
	return tour, nil
}

func (r *GreedTSP) precomputeDistanceCache(addresses []routeCacheModels.Address) error {

	if !r.or.processAndCacheDistances(addresses) {
		return fmt.Errorf("failed to process and cache distances")
	}

	size := len(addresses)
	var wg sync.WaitGroup
	var mu sync.Mutex // protect distanceCache from concurrent writes

	for i := 0; i < size; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() {
				if rec := recover(); rec != nil {
					log.Error().Interface("panic", rec).Int("i", i).Msg("goroutine panic recovered")
				}
			}()

			for j := 0; j < size; j++ {
				if i == j {
					continue
				}

				dc, err := r.rp.GetDistanceCache(addresses[i], addresses[j])
				if err != nil {
					// Cache miss — store 0.0 distance
					cd := entity.DistanceCache{
						FromAddress: addresses[i],
						ToAddress:   addresses[j],
						Distance:    0.0,
					}

					mu.Lock()
					if distanceCache[cd.FromAddress] == nil {
						distanceCache[cd.FromAddress] = make(map[routeCacheModels.Address]float64)
					}
					distanceCache[cd.FromAddress][cd.ToAddress] = cd.Distance
					mu.Unlock()
					continue
				}

				mu.Lock()
				if distanceCache[dc.FromAddress] == nil {
					distanceCache[dc.FromAddress] = make(map[routeCacheModels.Address]float64)
				}
				distanceCache[dc.FromAddress][dc.ToAddress] = dc.Distance
				mu.Unlock()
			}
		}(i)
	}

	wg.Wait()

	return nil
}

func (r *GreedTSP) findNearest(current routeCacheModels.Address, unvisited map[routeCacheModels.Address]struct{}) (routeCacheModels.Address, error) {
	if len(unvisited) == 0 {
		return routeCacheModels.Address{}, fmt.Errorf("no unvisited addresses")
	}

	closestAddr := routeCacheModels.Address{}
	minDistance := float64(1<<63 - 1) // Equivalent to Double.MAX_VALUE

	r.mu.RLock()
	defer r.mu.RUnlock()

	for addr := range unvisited {
		distance, _ := r.rp.GetDistanceCache(current, addr)
		if distance.Distance < minDistance {
			minDistance = distance.Distance
			closestAddr = addr
		}
	}

	if minDistance == float64(1<<63-1) {
		return routeCacheModels.Address{}, fmt.Errorf("no valid distance found")
	}
	return closestAddr, nil
}
