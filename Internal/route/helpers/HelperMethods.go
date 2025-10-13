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
	maxBatchesCapacity = 48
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
	log.Info().Int("unsaved_addresses", len(unsavedAddresses)).Msg("found unsaved addresses")
	return unsavedAddresses
}

func (hm *HelperMethods) CalculateEuclideanDistance(a, b routeCacheModels.Address) float64 {
	const EarthRadius = 6371.0 // km

	lat1 := a.Latitude * math.Pi / 180
	lon1 := a.Longitude * math.Pi / 180
	lat2 := b.Latitude * math.Pi / 180
	lon2 := b.Longitude * math.Pi / 180

	dLat := lat2 - lat1
	dLon := lon2 - lon1

	// Haversine formula
	sinLat := math.Sin(dLat / 2)
	sinLon := math.Sin(dLon / 2)
	h := sinLat*sinLat + math.Cos(lat1)*math.Cos(lat2)*sinLon*sinLon
	dist := 2 * EarthRadius * math.Asin(math.Sqrt(h))

	// Round to 2 decimal places
	return math.Round(dist*100) / 100
}

func (hm *HelperMethods) CalculateAddressPercentBetweenRoutes(baseRoute, newRoute []routeCacheModels.Address) int {

	m := make(map[routeCacheModels.Address]bool)

	for _, item := range baseRoute {
		m[item] = true
	}

	addressFound := 0
	for _, item := range newRoute {
		if m[item] {
			addressFound++
		}
	}

	return addressFound
}

func (hm *HelperMethods) RemoveDuplicatesFromNewRoute(baseRoute, newRoute []routeCacheModels.Address) []routeCacheModels.Address {

	// Use a map to track seen addresses
	seen := make(map[routeCacheModels.Address]bool)

	// Start with all addresses from baseRoute
	for _, addr := range baseRoute {
		seen[addr] = true
	}

	// Build the final route, starting with baseRoute
	finalRoute := append([]routeCacheModels.Address{}, baseRoute...)

	// Add only newRoute addresses that are not already seen
	for _, addr := range newRoute {
		if !seen[addr] {
			finalRoute = append(finalRoute, addr)
			seen[addr] = true
		}
	}

	return finalRoute
}

func (hm *HelperMethods) OrganiseStopsByDistance(stops []map[routeCacheModels.Address]float64) []routeCacheModels.Address {
	var newStops []routeCacheModels.Address

	for _, addrMap := range stops {
		var closestAddress routeCacheModels.Address
		smallestDistance := math.MaxFloat64 // start with largest possible float

		for address, distance := range addrMap {
			if distance < smallestDistance {
				smallestDistance = distance
				closestAddress = address
			}
		}

		// Append the closest address from this map
		newStops = append(newStops, closestAddress)
	}

	return newStops
}
