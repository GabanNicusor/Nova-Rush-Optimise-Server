package helpers

import (
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"errors"
	"fmt"
	"math"

	"github.com/rs/zerolog/log"
)

var (
	maxBatchesCapacity = 50
)

type HelperMethods struct {
	rp *repository.DistanceCacheRepository
}

func NewHelperMethods(rp *repository.DistanceCacheRepository) *HelperMethods {
	if rp == nil {
		panic("DistanceCacheRepository cannot be nil")
	}
	return &HelperMethods{rp: rp}
}

func (hm *HelperMethods) CreateOptimizedBatches(addresses []routeCacheModels.Address) [][]routeCacheModels.Address {
	var batches [][]routeCacheModels.Address
	for i := 0; i < len(addresses); i += maxBatchesCapacity {
		end := int(math.Min(float64(i+maxBatchesCapacity), float64(len(addresses))))
		batches = append(batches, addresses[i:end])
	}
	return batches
}

func (hm *HelperMethods) RemoveDuplicates(addresses []routeCacheModels.Address) []routeCacheModels.Address {

	// Assuming Address has a unique identifier or coordinates
	uniqueMap := make(map[string]routeCacheModels.Address)

	for _, addr := range addresses {
		// Use coordinates as key (assuming Lat, Lon fields exist)
		key := fmt.Sprintf("%f,%f", addr.Latitude, addr.Longitude)
		uniqueMap[key] = addr
	}

	uniqueAddresses := make([]routeCacheModels.Address, 0, len(uniqueMap))
	for _, addr := range uniqueMap {
		uniqueAddresses = append(uniqueAddresses, addr)
	}
	return uniqueAddresses
}

func (hm *HelperMethods) FlushCacheBatch(batch []entity.DistanceCache) error {
	if err := hm.rp.SaveDistanceCacheBatch(batch); err != nil {
		for _, item := range batch {
			log.Error().Err(err).
				Interface("from_address", item.FromAddress).
				Interface("to_address", item.ToAddress).
				Msg("failed to save distance cache (batch)")
		}
		return err
	}
	return nil
}

func (hm *HelperMethods) FindUnsavedDistances(addressBatch []routeCacheModels.Address) []routeCacheModels.Address {
	unsavedSet := make(map[routeCacheModels.Address]bool)

	for i := 0; i < len(addressBatch); i++ {
		for j := i + 1; j < len(addressBatch); j++ {
			add, err := hm.rp.GetDistanceCache(addressBatch[i], addressBatch[j])
			if err != nil {
				// Cache miss or error: include both addresses
				unsavedSet[addressBatch[i]] = true
				unsavedSet[addressBatch[j]] = true
				continue
			}

			// Check for invalid coordinates in the cached entry
			if add.FromAddress.Longitude == 0 && add.FromAddress.Latitude == 0 ||
				add.ToAddress.Longitude == 0 && add.ToAddress.Latitude == 0 {
				unsavedSet[addressBatch[i]] = true
				unsavedSet[addressBatch[j]] = true
			}
		}
	}

	// Convert set to slice
	unsavedAddresses := make([]routeCacheModels.Address, 0, len(unsavedSet))
	for addr := range unsavedSet {
		unsavedAddresses = append(unsavedAddresses, addr)
	}
	return unsavedAddresses
}

func (hm *HelperMethods) RemoveDuplicatesFromNewRoute(baseRoute, newRoute []routeCacheModels.Address) []routeCacheModels.Address {
	// Mark all baseRoute addresses as "to be excluded"
	seen := make(map[routeCacheModels.Address]bool)
	for _, addr := range baseRoute {
		seen[addr] = true
	}

	// Keep only addresses from newRoute that are not in baseRoute
	var filtered []routeCacheModels.Address
	for _, addr := range newRoute {
		if !seen[addr] {
			filtered = append(filtered, addr)
		}
	}

	return filtered
}

func (hm *HelperMethods) BuildDistanceMap(distances []entity.DistanceCache) map[string]entity.DistanceCache {
	result := make(map[string]entity.DistanceCache)

	for _, dc := range distances {
		key := fmt.Sprintf("distance_cache:%s:%s", dc.FromAddress.AddressComplete, dc.ToAddress.AddressComplete)
		result[key] = dc
	}
	return result
}

func (hm *HelperMethods) GetDistanceFromMap(anchorA, anchorB routeCacheModels.Address, distancesCache []entity.DistanceCache) (float64, error) {
	distances := hm.BuildDistanceMap(distancesCache)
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

	return getDistance(anchorA, anchorB)
}

func (hm *HelperMethods) CalculateTriangleAriaIfNewAddressIsNear(anchorA, anchorB, anchorC, newAddress routeCacheModels.Address) (bool, error) {
	//First Triangle
	var distAB, _ = hm.CalculateDistancesBetweenTwoAddresses(anchorA, anchorB)
	var distAC, _ = hm.CalculateDistancesBetweenTwoAddresses(anchorA, anchorC)
	var distCB, _ = hm.CalculateDistancesBetweenTwoAddresses(anchorB, anchorC)
	//For Three Triangle
	var distNA, _ = hm.CalculateDistancesBetweenTwoAddresses(newAddress, anchorA)
	var distNB, _ = hm.CalculateDistancesBetweenTwoAddresses(newAddress, anchorB)
	var distNC, _ = hm.CalculateDistancesBetweenTwoAddresses(newAddress, anchorC)

	var ariaFirst, _ = hm.CalculateTriangleArea(distAB, distAC, distCB)
	var firstNewTriangle, _ = hm.CalculateTriangleArea(distNA, distAB, distNB)  // PAB
	var secondNewTriangle, _ = hm.CalculateTriangleArea(distNB, distCB, distNC) // PBC
	var thirdNewTriangle, _ = hm.CalculateTriangleArea(distNC, distAC, distNA)  // PCA

	var areaSum = firstNewTriangle + secondNewTriangle + thirdNewTriangle

	var tolerance = ariaFirst * 1e-6

	diff := math.Abs(areaSum - ariaFirst)

	if diff < tolerance {
		return false, nil
	}

	return true, nil
}

func (hm *HelperMethods) CalculateTriangleArea(
	a, b, c float64,
) (float64, error) {

	// Validate triangle
	if a <= 0 || b <= 0 || c <= 0 {
		return 0, errors.New("invalid side length")
	}
	if a+b <= c || a+c <= b || b+c <= a {
		return 0, errors.New("triangle inequality violated")
	}

	s := (a + b + c) / 2

	area := math.Sqrt(
		s * (s - a) * (s - b) * (s - c),
	)

	return area, nil
}

func (hm *HelperMethods) CalculateDistancesBetweenTwoAddresses(from, to routeCacheModels.Address) (float64, error) {
	const R = 6371000.0

	phi1 := from.Latitude * math.Pi / 180
	phi2 := to.Latitude * math.Pi / 180

	dPhi := (to.Latitude - from.Latitude) * math.Pi / 180
	dLambda := (to.Longitude - from.Longitude) * math.Pi / 180

	a := math.Sin(dPhi/2)*math.Sin(dPhi/2) +
		math.Cos(phi1)*math.Cos(phi2)*
			math.Sin(dLambda/2)*math.Sin(dLambda/2)

	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))

	return R * c, nil
}

func (hm *HelperMethods) IsNewAddressBeforeFirstStop(dAB, dAP, dBP float64) bool {
	cosTheta := (dAB*dAB + dAP*dAP - dBP*dBP) / (2 * dAB * dAP)
	return cosTheta < 0
}
