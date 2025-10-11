package service

import (
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/route/helpers"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"fmt"
	"math"
	"sync"

	"github.com/rs/zerolog/log"
)

type GreedTSP struct {
	or *RouteService
	hp *helpers.HelperMethods
	rp *repository.DistanceCacheRepository
	mu sync.RWMutex
}

func NewGreedTSP(db *repository.DistanceCacheRepository, or *RouteService, hp *helpers.HelperMethods) *GreedTSP {
	return &GreedTSP{
		rp: db,
		or: or,
		hp: hp,
	}
}

var distanceCache = make(map[routeCacheModels.Address]map[routeCacheModels.Address]float64)

func (r *GreedTSP) GreedyInitialSolution(addresses []routeCacheModels.Address, startingAddress routeCacheModels.Address, endAddress *routeCacheModels.Address) ([]routeCacheModels.Address, error) {
	if endAddress != nil {
		found := false
		for _, addr := range addresses {
			if addr == *endAddress {
				found = true
				break
			}
		}
		if !found {
			addresses = append(addresses, *endAddress)
		}
	}

	// Populate distance cache in memory
	err := r.precomputeDistanceCache(addresses)
	if err != nil {
		return []routeCacheModels.Address{}, err
	}

	var tour []routeCacheModels.Address
	unvisited := make(map[routeCacheModels.Address]struct{})
	for _, addr := range addresses {
		unvisited[addr] = struct{}{}
	}
	delete(unvisited, startingAddress)

	// If endAddress is not provided, find the farthest one
	var selectedEnd routeCacheModels.Address
	if endAddress != nil {
		selectedEnd = *endAddress
	} else {
		var maxDist float64 = -1
		for addr := range unvisited {
			dist, err := r.rp.GetDistanceCache(startingAddress, addr)
			if err != nil {
				continue // skip if distance cache not found
			}
			if dist.Distance > maxDist {
				maxDist = dist.Distance
				selectedEnd = addr
			}
		}
		if maxDist < 0 {
			return nil, fmt.Errorf("could not determine farthest address")
		}
	}

	// Mark the farthest or end address as reserved (to visit last)
	delete(unvisited, selectedEnd)

	current := startingAddress
	tour = append(tour, current)

	// Visit all except the end address
	for len(unvisited) > 0 {
		nearest, err := r.findNearestTowardEnd(current, unvisited, selectedEnd)
		if err != nil {
			return nil, err
		}
		tour = append(tour, nearest)
		delete(unvisited, nearest)
		current = nearest
	}

	// Finally, go to the selected end address
	tour = append(tour, selectedEnd)

	return tour, nil
}

func (r *GreedTSP) findNearestTowardEnd(
	current routeCacheModels.Address,
	unvisited map[routeCacheModels.Address]struct{},
	end routeCacheModels.Address,
) (routeCacheModels.Address, error) {
	if len(unvisited) == 0 {
		return routeCacheModels.Address{}, fmt.Errorf("no unvisited addresses")
	}

	var best routeCacheModels.Address
	minScore := math.MaxFloat64

	r.mu.RLock()
	defer r.mu.RUnlock()

	for addr := range unvisited {
		distCur, err1 := r.rp.GetDistanceCache(current, addr)

		if err1 != nil {
			continue
		}

		// Weighted combination
		score := distCur.Distance
		if score < minScore {
			minScore = score
			best = addr
		}
	}

	if minScore == math.MaxFloat64 {
		return routeCacheModels.Address{}, fmt.Errorf("no valid distances")
	}
	return best, nil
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
					dist := r.hp.CalculateEuclideanDistance(addresses[i], addresses[j])
					var addr []routeCacheModels.Address
					addr = append(addr, addresses[i])
					addr = append(addr, addresses[j])

					cd := entity.DistanceCache{
						FromAddress: addresses[i],
						ToAddress:   addresses[j],
						Distance:    dist,
					}
					errSavingEuclidean := r.rp.SaveDistanceCache(cd)
					if errSavingEuclidean != nil {
						continue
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
