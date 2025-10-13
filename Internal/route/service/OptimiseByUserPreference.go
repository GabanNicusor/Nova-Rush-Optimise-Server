package service

import (
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/route/helpers"
	"NovaRushOptimiseServer/Internal/routeCacheModels"

	"github.com/rs/zerolog/log"
)

type OptimiseByUserPreference struct {
	rp  *repository.DistanceCacheRepository
	ors *ORSService
	hm  *helpers.HelperMethods
}

func (oup *OptimiseByUserPreference) OptimiseRouteByUserPreference(baseRoute, newRoute []routeCacheModels.Address) []routeCacheModels.Address {
	routeWithoutBaseRouteAddresses := oup.hm.RemoveDuplicatesFromNewRoute(baseRoute, newRoute)
	return oup.optimise(baseRoute, routeWithoutBaseRouteAddresses)
}

func (oup *OptimiseByUserPreference) optimise(baseRoute, newRoute []routeCacheModels.Address) []routeCacheModels.Address {
	var finalRoute []routeCacheModels.Address

	for i := 0; i < len(baseRoute); i++ {
		finalRoute = append(finalRoute, baseRoute[i])
		var nearAnchorAddresses []map[routeCacheModels.Address]float64

		for j := 0; j < len(newRoute); j++ {
			var nextBase routeCacheModels.Address
			if i+1 < len(baseRoute) {
				nextBase = baseRoute[i+1]
			} else {
				break
			}

			ratio, err := oup.calculateAnchorDistance(baseRoute[i], newRoute[j], nextBase)
			if err != nil {
				log.Error().Err(err).Msg("CalculateAnchorDistance")
				continue
			}

			if ratio[newRoute[j]] <= 2 {
				newAnchor := map[routeCacheModels.Address]float64{
					newRoute[j]: ratio[newRoute[j]],
				}
				nearAnchorAddresses = append(nearAnchorAddresses, newAnchor)
			}
		}

		// Remove inserted addresses from newRoute
		for _, addrMap := range nearAnchorAddresses {
			for address := range addrMap {
				newRoute = removeAddress(newRoute, address)
			}
		}

		// Organize nearest stops and append
		organisedStops := oup.hm.OrganiseStopsByDistance(nearAnchorAddresses)
		finalRoute = append(finalRoute, organisedStops...)
		if len(newRoute) > 0 {
			return oup.optimise(finalRoute, newRoute)
		}
	}

	return finalRoute
}

// ----------------------------HELPERS METHODS---------------------------
func removeAddress(slice []routeCacheModels.Address, addr routeCacheModels.Address) []routeCacheModels.Address {
	var newSlice []routeCacheModels.Address
	for _, a := range slice {
		if a != addr {
			newSlice = append(newSlice, a)
		}
	}
	return newSlice
}

func (oup *OptimiseByUserPreference) calculateAnchorDistance(anchorA, newStop, anchorB routeCacheModels.Address) (map[routeCacheModels.Address]float64, error) {
	distBetweenAnchors, err1 := oup.rp.GetDistanceCache(anchorA, anchorB)
	response := make(map[routeCacheModels.Address]float64)

	if err1 != nil {
		distGet, errGetDistance := oup.ors.GetDistanceBetweenTwoAddresses(anchorB, anchorA)
		if errGetDistance != nil {
			return nil, errGetDistance
		}
		distBetweenAnchors = distGet
		return nil, err1
	}

	a, err2 := oup.rp.GetDistanceCache(anchorA, newStop)
	if err2 != nil {
		secA, errGet1 := oup.ors.GetDistanceBetweenTwoAddresses(anchorA, newStop)
		if errGet1 != nil {
			return nil, errGet1
		}
		a = secA
	}

	b, err3 := oup.rp.GetDistanceCache(newStop, anchorB)
	if err3 != nil {
		secB, errGet2 := oup.ors.GetDistanceBetweenTwoAddresses(newStop, anchorB)
		if errGet2 != nil {
			return nil, errGet2
		}
		b = secB
	}

	ratio := a.Distance + b.Distance/distBetweenAnchors.Distance
	response[newStop] = ratio
	return response, nil
}
