package service

import (
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/enums"
	"NovaRushOptimiseServer/Internal/route/helpers"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"math"
	"sync"

	"github.com/rs/zerolog/log"
)

type GreedTSP struct {
	or  *RouteService
	ors *ORSService
	hm  *helpers.HelperMethods
	rp  *repository.DistanceCacheRepository
	oup *OptimiseByUserPreference
	mu  sync.RWMutex
}

func NewGreedTSP(db *repository.DistanceCacheRepository, or *RouteService, ors *ORSService, hm *helpers.HelperMethods, oup *OptimiseByUserPreference) *GreedTSP {
	return &GreedTSP{
		rp:  db,
		or:  or,
		ors: ors,
		hm:  hm,
		oup: oup,
	}
}

var distanceCache = make(map[routeCacheModels.Address]map[routeCacheModels.Address]float64)

func (r *GreedTSP) GreedyInitialSolution(addresses []routeCacheModels.Address, startingAddress routeCacheModels.Address) ([]routeCacheModels.Address, error) {

	// Populate distance cache in memory
	err := r.precomputeDistanceCache(addresses)
	if err != nil {
		return []routeCacheModels.Address{}, err
	}

	distanceCacheMap, errGetDistCache := r.rp.GetDistancesForAddresses(addresses)
	if errGetDistCache != nil {
		return []routeCacheModels.Address{}, errGetDistCache
	}

	finalRoute, leftAddresses, errOptimise := r.findNearestTowardEnd(startingAddress, addresses, distanceCacheMap)

	if errOptimise != nil {
		return []routeCacheModels.Address{}, errOptimise
	}
	if len(leftAddresses) > 0 {
		return r.oup.OptimiseRouteByUserPreference(enums.Nearest, finalRoute, leftAddresses), nil
	}

	final := r.hm.RemoveDuplicates(finalRoute)
	return final, nil
}

func (r *GreedTSP) findNearestTowardEnd(
	startAddress routeCacheModels.Address,
	baseRoute []routeCacheModels.Address,
	distanceCache []entity.DistanceCache,
) ([]routeCacheModels.Address, []routeCacheModels.Address, error) {

	if len(baseRoute) == 0 {
		return []routeCacheModels.Address{}, []routeCacheModels.Address{}, nil
	}

	nearestAddress, err := r.findNearestFirstAddress(startAddress, baseRoute, distanceCache)
	if err != nil {
		return []routeCacheModels.Address{}, []routeCacheModels.Address{}, err
	}

	// Build route: nearest first, then others (your idea)
	var route []routeCacheModels.Address

	route = append(route, nearestAddress)
	for _, addr := range baseRoute {
		if addr != nearestAddress {
			route = append(route, addr)
		}
	}

	// Track which addresses have been added to finalRoute to avoid duplicates
	added := make(map[routeCacheModels.Address]bool)
	var finalRoute []routeCacheModels.Address
	var uncachedAddress []routeCacheModels.Address

	// Start with the first address
	finalRoute = append(finalRoute, nearestAddress)
	added[nearestAddress] = true

	// For each position in the initial route order, pick the nearest *not yet added* address
	for i := 0; i < len(route) && len(finalRoute) < len(baseRoute); i++ {
		current := route[i]

		var bestNext routeCacheModels.Address
		var minDist = math.MaxFloat64
		var found bool

		// Look for the nearest address to `current` that hasn't been added yet
		for j := 0; j < len(route); j++ {
			candidate := route[j]
			if added[candidate] {
				continue
			}

			dist, errGetDist := r.hm.GetDistanceFromMap(current, candidate, distanceCache)
			if errGetDist != nil {
				uncachedAddress = append(uncachedAddress, candidate)
				continue
			}

			if dist < minDist {
				minDist = dist
				bestNext = candidate
				found = true
			}
		}

		if found {
			finalRoute = append(finalRoute, bestNext)
			added[bestNext] = true
		}
	}

	if len(finalRoute) < len(baseRoute) {
		for _, addr := range route {
			if !added[addr] {
				finalRoute = append(finalRoute, addr)
				added[addr] = true
			}
		}
	}

	// Deduplicate uncached addresses
	seen := make(map[routeCacheModels.Address]bool)
	var uniqueUncached []routeCacheModels.Address
	for _, addr := range uncachedAddress {
		if !seen[addr] {
			seen[addr] = true
			uniqueUncached = append(uniqueUncached, addr)
		}
	}

	if len(uniqueUncached) > 0 {
		errCache := r.precomputeDistanceCache(uniqueUncached)
		if errCache != nil {
			return []routeCacheModels.Address{}, uniqueUncached, errCache
		}
	}

	return finalRoute, uniqueUncached, nil
}

func (r *GreedTSP) precomputeDistanceCache(addresses []routeCacheModels.Address) error {
	_, errProcessCache := r.or.processAndCacheDistances(addresses)

	if errProcessCache != nil {
		return errProcessCache
	}

	size := len(addresses)
	var wg sync.WaitGroup
	var mu sync.Mutex // protect distanceCache from concurrent writes
	var leftAddresses []routeCacheModels.Address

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
					leftAddresses = append(leftAddresses, addresses[i])
					leftAddresses = append(leftAddresses, addresses[j])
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

		if len(leftAddresses) > 0 {
			_, errProcessCache1 := r.or.processAndCacheDistances(addresses)
			if errProcessCache1 != nil {
				return errProcessCache1
			}

		}
	}

	wg.Wait()

	return nil
}

func (r *GreedTSP) findNearestFirstAddress(startAddress routeCacheModels.Address, baseRoute []routeCacheModels.Address, distancesCache []entity.DistanceCache) (routeCacheModels.Address, error) {
	nearest := routeCacheModels.RatioResult{
		Address: startAddress,
		Ratio:   float64(1<<63 - 1),
	}

	var leftNotCachedAddress []routeCacheModels.Address

	getNearest := func(baseRoute []routeCacheModels.Address) {
		for _, addr := range baseRoute {
			dist, errGetDist := r.hm.GetDistanceFromMap(startAddress, addr, distancesCache)
			if errGetDist != nil {
				leftNotCachedAddress = append(leftNotCachedAddress, addr)
			}

			if dist < nearest.Ratio {
				nearest.Address = addr
				nearest.Ratio = dist
			}
		}
	}

	getNearest(baseRoute)

	if len(leftNotCachedAddress) > 0 {
		_, errPrecompute := r.or.processAndCacheDistances(leftNotCachedAddress)

		if errPrecompute != nil {
			return routeCacheModels.Address{}, errPrecompute
		}
		getNearest(leftNotCachedAddress)
		leftNotCachedAddress = nil
	}
	return nearest.Address, nil
}
