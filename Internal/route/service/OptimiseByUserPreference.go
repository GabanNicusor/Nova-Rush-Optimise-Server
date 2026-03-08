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
	inserted := make(map[string]bool)

	toKey := func(a routeCacheModels.Address) string {
		return fmt.Sprintf("%.6f,%.6f", a.Latitude, a.Longitude)
	}

	allAddresses := append(baseRoute, newRoute...)
	distancesMap, _ := oup.rp.GetDistancesForAddresses(allAddresses)

	for i := 0; i < len(baseRoute)-1; i++ {
		current := baseRoute[i]
		next := baseRoute[i+1]

		if !inserted[toKey(current)] {
			finalRoute = append(finalRoute, current)
			inserted[toKey(current)] = true
		}

		// --- Worker pool setup ---
		type job struct{ addr routeCacheModels.Address }
		type result struct {
			res routeCacheModels.RatioResult
			ok  bool
		}

		numWorkers := 20
		jobs := make(chan job, len(newRoute))
		resultsChan := make(chan result, len(newRoute))
		var wg sync.WaitGroup

		worker := func() {
			defer wg.Done()
			for j := range jobs {
				if inserted[toKey(j.addr)] {
					continue
				}

				if optimiseType == enums.Shortest {
					ratioRes, err := oup.calculateAnchorDistance(current, j.addr, next, distancesMap)
					if err == nil && ratioRes.Ratio < 1.40 {
						resultsChan <- result{res: ratioRes, ok: true}
					} else {
						resultsChan <- result{ok: false}
					}
				} else {
					nearestAddress, err1 := oup.findNearestAddress(current, j.addr, next, distancesMap)
					if err1 == nil {
						resultsChan <- result{res: nearestAddress, ok: true}
					} else {
						resultsChan <- result{ok: false}
					}
				}
			}
		}

		wg.Add(numWorkers)
		for w := 0; w < numWorkers; w++ {
			go worker()
		}
		for _, candidate := range newRoute {
			jobs <- job{addr: candidate}
		}
		close(jobs)

		go func() {
			wg.Wait()
			close(resultsChan)
		}()

		inBetween := make([]routeCacheModels.RatioResult, 0)
		for r := range resultsChan {
			if r.ok && !inserted[toKey(r.res.Address)] {
				inBetween = append(inBetween, r.res)
			}
		}

		sort.Slice(inBetween, func(i, j int) bool {
			return inBetween[i].Ratio < inBetween[j].Ratio
		})

		isBeforeAnchorA := make([]routeCacheModels.Address, 0)
		isAfterAnchorB := make([]routeCacheModels.Address, 0)

		for _, r := range inBetween {
			added := false
			if i > 0 && i <= len(baseRoute)-2 {
				checkTriangle, _ := oup.hm.CalculateTriangleAriaIfNewAddressIsNear(baseRoute[i-1], next, current, r.Address)
				if checkTriangle {
					distAB, _ := oup.hm.CalculateDistancesBetweenTwoAddresses(current, next)
					distAP, _ := oup.hm.CalculateDistancesBetweenTwoAddresses(current, r.Address)
					distBP, _ := oup.hm.CalculateDistancesBetweenTwoAddresses(next, r.Address)

					if oup.hm.IsNewAddressBeforeFirstStop(distAB, distAP, distBP) {
						isBeforeAnchorA = append(isBeforeAnchorA, r.Address)
					} else {
						isAfterAnchorB = append(isAfterAnchorB, r.Address)
					}
					added = true
				}
			}

			if !added {
				finalRoute = append(finalRoute, r.Address)
				inserted[toKey(r.Address)] = true
			}
		}

		for _, a := range isBeforeAnchorA {
			lastIdx := len(finalRoute) - 1
			if lastIdx >= 0 {
				finalRoute = append(finalRoute[:lastIdx], append([]routeCacheModels.Address{a}, finalRoute[lastIdx:]...)...)
				inserted[toKey(a)] = true
			}
		}

		if !inserted[toKey(next)] {
			finalRoute = append(finalRoute, next)
			inserted[toKey(next)] = true
		}

		for _, a := range isAfterAnchorB {
			finalRoute = append(finalRoute, a)
			inserted[toKey(a)] = true
		}
	}

	for _, addr := range newRoute {
		if !inserted[toKey(addr)] {
			finalRoute = append(finalRoute, addr)
			inserted[toKey(addr)] = true
		}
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

func (oup *OptimiseByUserPreference) getAnchorDistance(anchorA, newStop, anchorB routeCacheModels.Address, distancesCache []entity.DistanceCache) (routeCacheModels.DistanceRatioTriplet, error) {

	// Fetch distances from the map
	distAB, err := oup.hm.GetDistanceFromMap(anchorA, anchorB, distancesCache)

	if err != nil {
		notFound = append(notFound, anchorA)
		notFound = append(notFound, anchorB)
	}

	distAStop, err := oup.hm.GetDistanceFromMap(anchorA, newStop, distancesCache)
	if err != nil {
		notFound = append(notFound, anchorA)
		notFound = append(notFound, newStop)
	}

	distStopB, err := oup.hm.GetDistanceFromMap(newStop, anchorB, distancesCache)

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
