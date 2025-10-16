package service

import (
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/route/helpers"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"fmt"
	"math"
	"sort"

	"github.com/rs/zerolog/log"
)

type OptimiseByUserPreference struct {
	rp  *repository.DistanceCacheRepository
	ors *ORSService
	hm  *helpers.HelperMethods
}

func NewOptimiseByUserPreference(rp *repository.DistanceCacheRepository, ors *ORSService, hm *helpers.HelperMethods) *OptimiseByUserPreference {
	return &OptimiseByUserPreference{
		rp:  rp,
		ors: ors,
		hm:  hm,
	}
}

// ---------------------------- PUBLIC ----------------------------

func (oup *OptimiseByUserPreference) OptimiseRouteByUserPreference(baseRoute, newRoute []routeCacheModels.Address) []routeCacheModels.Address {
	// Always copy slices — never mutate user data
	baseCopy := append([]routeCacheModels.Address{}, baseRoute...)
	newCopy := append([]routeCacheModels.Address{}, newRoute...)

	// Remove exact duplicates within newRoute
	cleanNew := oup.hm.RemoveDuplicates(newCopy)

	// Filter out baseRoute addresses from newRoute (by coordinates, tolerant to float rounding)
	cleanNew = oup.hm.RemoveDuplicatesFromNewRoute(baseCopy, cleanNew)
	return oup.optimiseStrict(baseCopy, cleanNew)
}

// Optimises but NEVER changes baseRoute order
func (oup *OptimiseByUserPreference) optimiseStrict(baseRoute, newRoute []routeCacheModels.Address) []routeCacheModels.Address {
	finalRoute := make([]routeCacheModels.Address, 0, len(baseRoute)+len(newRoute))
	inserted := make(map[string]bool) // use string key for float-safe comparisons

	toKey := func(a routeCacheModels.Address) string {
		return fmt.Sprintf("%.6f,%.6f", a.Latitude, a.Longitude)
	}

	for _, a := range baseRoute {
		inserted[toKey(a)] = true
	}

	for i := 0; i < len(baseRoute); i++ {
		current := baseRoute[i]
		finalRoute = append(finalRoute, current)
		finalRoute = append(finalRoute)
		if i+1 >= len(baseRoute) {
			break
		}

		next := baseRoute[i+1]
		var inBetween []routeCacheModels.RatioResult

		for _, stop := range newRoute {
			if inserted[toKey(stop)] {
				continue
			}

			ratioRes, err := oup.calculateAnchorDistance(current, stop, next)
			if err != nil {
				continue
			}

			if ratioRes.Ratio < 2.0 {
				inBetween = append(inBetween, ratioRes)
			}

			for j, addr := range newRoute {
				if addr == stop {
					newRoute = append(newRoute[:j], newRoute[j+1:]...)
					break
				}
			}

		}

		// Sort in-between stops by ratio ascending
		sort.Slice(inBetween, func(i, j int) bool {
			return inBetween[i].Ratio < inBetween[j].Ratio
		})

		for _, r := range inBetween {
			finalRoute = append(finalRoute, r.Address)
			inserted[toKey(r.Address)] = true
		}
	}
	log.Info().Int("exit", len(finalRoute)).Msg("Exit")
	return finalRoute
}

// ---------------------------- HELPER METHODS ----------------------------

// calculateAnchorDistance computes (distanceA + distanceB) / distanceBetweenAnchors
// rounded to 2 decimals, returns RatioResult
func (oup *OptimiseByUserPreference) calculateAnchorDistance(anchorA, newStop, anchorB routeCacheModels.Address) (routeCacheModels.RatioResult, error) {
	const kmToMeters = 1000.0

	// Distance between anchors
	distAB, err := oup.rp.GetDistanceCache(anchorA, anchorB)
	if err != nil {
		distAB, err = oup.fetchAndSaveDistance(anchorA, anchorB)
		if err != nil {
			return routeCacheModels.RatioResult{}, err
		}
	}

	// Distance from anchorA -> newStop
	distAStop, err := oup.rp.GetDistanceCache(anchorA, newStop)
	if err != nil {
		distAStop, err = oup.fetchAndSaveDistance(anchorA, newStop)
		if err != nil {
			return routeCacheModels.RatioResult{}, err
		}
	}

	// Distance from newStop -> anchorB
	distStopB, err := oup.rp.GetDistanceCache(newStop, anchorB)
	if err != nil {
		distStopB, err = oup.fetchAndSaveDistance(newStop, anchorB)
		if err != nil {
			return routeCacheModels.RatioResult{}, err
		}
	}

	ratio := (distAStop.Distance*kmToMeters + distStopB.Distance*kmToMeters) / distAB.Distance * kmToMeters
	ratio = math.Round(ratio*100) / 100

	return routeCacheModels.RatioResult{
		Address: newStop,
		Ratio:   ratio,
	}, nil
}

// fetchAndSaveDistance calls ORS if not cached, then saves it
func (oup *OptimiseByUserPreference) fetchAndSaveDistance(from, to routeCacheModels.Address) (entity.DistanceCache, error) {
	dist, err := oup.ors.GetDistanceBetweenTwoAddresses(from, to)
	if err != nil {
		return entity.DistanceCache{}, err
	}
	if err := oup.rp.SaveDistanceCache(dist); err != nil {
		log.Printf("Error saving distance cache: %v\n", err)
	}
	return dist, nil
}
