package service

import (
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/enums"
	"NovaRushOptimiseServer/Internal/route/helpers"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"fmt"
	"math"
	"sort"
	"sync"

	"github.com/rs/zerolog/log"
)

type OptimiseByUserPreference struct {
	rp  *repository.DistanceCacheRepository
	rs  *RouteService
	ors *ORSService
	hm  *helpers.HelperMethods
}

func NewOptimiseByUserPreference(rp *repository.DistanceCacheRepository, rs *RouteService, hm *helpers.HelperMethods, ors *ORSService) *OptimiseByUserPreference {
	return &OptimiseByUserPreference{
		rp:  rp,
		rs:  rs,
		hm:  hm,
		ors: ors,
	}
}

var notFound []routeCacheModels.Address

// ---------------------------- PUBLIC ----------------------------

func (oup *OptimiseByUserPreference) OptimiseRouteByUserPreference(optimiseType enums.OptimiseType, baseRoute, newRoute []routeCacheModels.Address) []routeCacheModels.Address {
	// Always copy slices — never mutate user data
	baseCopy := append([]routeCacheModels.Address{}, baseRoute...)
	newCopy := append([]routeCacheModels.Address{}, newRoute...)

	// Remove exact duplicates within newRoute
	cleanNew := oup.hm.RemoveDuplicates(newCopy)

	// Filter out baseRoute addresses from newRoute (by coordinates, tolerant to float rounding)
	cleanNew = oup.hm.RemoveDuplicatesFromNewRoute(baseCopy, cleanNew)

	finalRoute, err := oup.optimiseStrict(optimiseType, baseCopy, cleanNew)

	if err != nil {
		return nil
	}
	return finalRoute
}

func (oup *OptimiseByUserPreference) optimiseStrict(optimiseType enums.OptimiseType, baseRoute, newRoute []routeCacheModels.Address) ([]routeCacheModels.Address, error) {
	finalRoute := make([]routeCacheModels.Address, 0, len(baseRoute)+len(newRoute))
	inserted := make(map[string]bool) // tracks inserted addresses

	toKey := func(a routeCacheModels.Address) string {
		return fmt.Sprintf("%.6f,%.6f", a.Latitude, a.Longitude)
	}

	// Mark baseRoute as already inserted
	for _, a := range baseRoute {
		inserted[toKey(a)] = true
	}

	allAddresses := append(baseRoute, newRoute...)
	distancesMap, err := oup.rp.GetDistancesForAddresses(allAddresses)

	if err != nil {
		log.Err(err)
	}

	if len(distancesMap) == 0 {
		res, errProcessCacheDist := oup.rs.processAndCacheDistances(allAddresses)
		if errProcessCacheDist != nil {
			return nil, errProcessCacheDist
		}
		distancesMap = append(distancesMap, res...)
	}

	for i := 0; i < len(baseRoute); i++ {
		current := baseRoute[i]
		finalRoute = append(finalRoute, current)

		if i+1 >= len(baseRoute) {
			break
		}
		next := baseRoute[i+1]

		// --- Worker pool setup ---
		type job struct {
			addr routeCacheModels.Address
		}
		type result struct {
			res routeCacheModels.RatioResult
			ok  bool
		}

		numWorkers := 20 // adjust based on CPU cores
		jobs := make(chan job, len(newRoute))
		resultsChan := make(chan result, len(newRoute))
		var wg sync.WaitGroup
		var mu sync.Mutex // protect distanceCache from concurrent writes

		// Worker function
		worker := func() {
			for j := range jobs {
				if inserted[toKey(j.addr)] {
					resultsChan <- result{ok: false}
					continue
				}
				mu.Lock()

				if optimiseType == enums.Shortest {
					ratioRes, err := oup.calculateAnchorDistance(current, j.addr, next, distancesMap)

					if err != nil {
						log.Err(err)
					}

					if err == nil && ratioRes.Ratio <= 1.4 {
						resultsChan <- result{res: ratioRes, ok: true}
					} else {
						resultsChan <- result{ok: false}
					}
				} else if optimiseType == enums.Nearest {
					nearestAddress, err1 := oup.findNearestAddress(current, j.addr, next, distancesMap)

					if err1 != nil {
						log.Err(err)
					}

					if err1 == nil {
						resultsChan <- result{res: nearestAddress, ok: true}
					} else {
						resultsChan <- result{ok: false}
					}
				}
				mu.Unlock()
			}
			wg.Done()
		}

		// Start workers
		wg.Add(numWorkers)
		for w := 0; w < numWorkers; w++ {
			go worker()
		}

		// Send jobs
		for _, candidate := range newRoute {
			jobs <- job{addr: candidate}
		}
		close(jobs)

		// Wait for workers in a goroutine
		go func() {
			wg.Wait()
			close(resultsChan)
		}()

		// Collect results
		inBetween := make([]routeCacheModels.RatioResult, 0)
		removeKeys := make(map[string]bool)
		for r := range resultsChan {
			if r.ok {
				inBetween = append(inBetween, r.res)
				removeKeys[toKey(r.res.Address)] = true
			}
		}

		// Sort by best ratio
		sort.Slice(inBetween, func(i, j int) bool {
			return inBetween[i].Ratio < inBetween[j].Ratio
		})

		// Add to final route and mark as inserted
		for _, r := range inBetween {
			finalRoute = append(finalRoute, r.Address)
			inserted[toKey(r.Address)] = true
		}

		// Filter newRoute to remove used ones
		filtered := newRoute[:0]
		for _, addr := range newRoute {
			if !removeKeys[toKey(addr)] {
				filtered = append(filtered, addr)
			}
		}
		newRoute = filtered
	}

	if len(notFound) > 0 {
		_, errReCache := oup.rs.processAndCacheDistances(notFound)
		if errReCache != nil {
			return nil, errReCache
		}
		notFound = nil
	}
	return finalRoute, nil
}

// ---------------------------- HELPER METHODS ----------------------------
func (oup *OptimiseByUserPreference) findNearestAddress(anchorA, newStop, anchorB routeCacheModels.Address, distanceCache []entity.DistanceCache) (routeCacheModels.RatioResult, error) {
	distanceRatioTriplet, err := oup.getAnchorDistance(anchorA, newStop, anchorB, distanceCache)
	if err != nil {
		return routeCacheModels.RatioResult{}, err
	}

	return routeCacheModels.RatioResult{
		Address: newStop,
		Ratio:   distanceRatioTriplet.AnchorAToNewStop,
	}, nil
}

func (oup *OptimiseByUserPreference) calculateAnchorDistance(anchorA, newStop, anchorB routeCacheModels.Address, distancesCache []entity.DistanceCache) (routeCacheModels.RatioResult, error) {
	const kmToMeters = 1000.0
	distanceRatioTriplet, err := oup.getAnchorDistance(anchorA, newStop, anchorB, distancesCache)
	if err != nil {
		return routeCacheModels.RatioResult{}, err
	}

	// Compute ratio
	ratio := (distanceRatioTriplet.AnchorAToNewStop*kmToMeters + distanceRatioTriplet.NewStopToAnchorB*kmToMeters) / (distanceRatioTriplet.DistanceAB * kmToMeters)
	ratio = math.Round(ratio*100) / 100

	return routeCacheModels.RatioResult{
		Address: newStop,
		Ratio:   ratio,
	}, nil
}

func (oup *OptimiseByUserPreference) buildDistanceMap(distances []entity.DistanceCache) map[string]entity.DistanceCache {
	result := make(map[string]entity.DistanceCache)

	for _, dc := range distances {
		key := fmt.Sprintf("distance_cache:%s:%s", dc.FromAddress.AddressComplete, dc.ToAddress.AddressComplete)
		result[key] = dc
	}
	return result
}

func (oup *OptimiseByUserPreference) getAnchorDistance(anchorA, newStop, anchorB routeCacheModels.Address, distancesCache []entity.DistanceCache) (routeCacheModels.DistanceRatioTriplet, error) {
	distances := oup.buildDistanceMap(distancesCache)
	// Helper to look up distance in the map
	getDistance := func(from, to routeCacheModels.Address) (float64, error) {
		key1 := fmt.Sprintf("distance_cache:%s:%s", from.AddressComplete, to.AddressComplete)
		key2 := fmt.Sprintf("distance_cache:%s:%s", to.AddressComplete, from.AddressComplete)

		if dc, ok := distances[key1]; ok {
			return dc.Distance, nil
		}
		if dc, ok := distances[key2]; ok {
			return dc.Distance, nil
		}
		return 0, fmt.Errorf("distance not found for %s -> %s", from.AddressComplete, to.AddressComplete)
	}

	// Fetch distances from the map
	distAB, err := getDistance(anchorA, anchorB)
	if err != nil {
		notFound = append(notFound, anchorA)
		notFound = append(notFound, anchorB)
	}

	distAStop, err := getDistance(anchorA, newStop)
	if err != nil {
		notFound = append(notFound, anchorA)
		notFound = append(notFound, newStop)
	}

	distStopB, err := getDistance(newStop, anchorB)

	if err != nil {
		notFound = append(notFound, newStop)
		notFound = append(notFound, anchorB)

	}

	if len(notFound) > 1 {
		removeDuplicates := oup.hm.RemoveDuplicates(notFound)
		notFound = removeDuplicates
	}

	return routeCacheModels.DistanceRatioTriplet{
		DistanceAB:       distAB,
		AnchorAToNewStop: distAStop,
		NewStopToAnchorB: distStopB,
	}, nil
}
