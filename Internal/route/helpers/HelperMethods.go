package helpers

import (
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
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
