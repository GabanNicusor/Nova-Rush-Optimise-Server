package service

import (
	"NovaRushOptimiseServer/Internal/db"
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sync"

	"github.com/dgraph-io/badger/v4"
	"github.com/rs/zerolog/log"
)

type OpenRouteService struct {
	db *db.DB
	rp *repository.DistanceCacheRepository
}

func NewOpenRouteService(db *repository.DistanceCacheRepository) *OpenRouteService {
	if db == nil {
		log.Fatal().Msg("Provided BadgerDB instance is nil")
	}
	return &OpenRouteService{rp: db}
}

var (
	ApiKey             = "5b3ce3597851110001cf6248c7e0fa71833e4efc9548c0d2cdc0f45d"
	OrsUrl             = "https://api.openrouteservice.org/v2/matrix/driving-car"
	maxBatchesCapacity = 48
)

func (r *OpenRouteService) processAndCacheDistances(addressList []routeCacheModels.Address) bool {
	// Create a list of unique coordinates from the Address objects
	//Tested
	uniqueAddresses := r.removeDuplicates(addressList)

	//Tested
	startBatches := r.createOptimizedBatches(uniqueAddresses)

	err := r.processBatches(startBatches)

	if err != nil {
		return false
	}
	return true
}

func (r *OpenRouteService) processBatches(startBatches [][]routeCacheModels.Address) error {
	var wg sync.WaitGroup
	var newBatches [][]routeCacheModels.Address
	var errChan = make(chan error, len(startBatches))
	mu := sync.Mutex{} // For thread-safe appending to newBatches

	for i, batch := range startBatches {
		// Adjust condition based on actual maxResponse constraint
		if len(batch) > 0 && len(batch) <= 50 { // Example: Limit batch size to 50
			wg.Add(1)
			go func(index int, startBatch []routeCacheModels.Address) {
				defer wg.Done()

				unsavedAddresses := r.findUnsavedDistances(startBatch)
				if len(unsavedAddresses) > 50 {
					mu.Lock()
					newBatches = append(newBatches, unsavedAddresses[:50])
					mu.Unlock()
					// Log or handle remaining addresses if needed
				}

				log.Info().Int("batch_index", index).Int("unsaved", len(unsavedAddresses)).Msg("Processing batch")
				if len(unsavedAddresses) > 0 && len(unsavedAddresses) <= 50 {
					distances, err := r.getDistancesForBatch(unsavedAddresses, unsavedAddresses)
					if err != nil {
						log.Error().Int("batch_index", index).Err(err).Msg("Error fetching distances")
						errChan <- err
						return
					}
					mu.Lock()
					if err := r.cacheDistances(distances); err != nil {
						log.Error().Int("batch_index", index).Err(err).Msg("Error caching distances")
						errChan <- err
						return
					}
					mu.Unlock()
				}
			}(i, batch)
		}
	}

	wg.Wait()
	close(errChan)

	// Collect and return errors
	var allErrors []error
	for err := range errChan {
		allErrors = append(allErrors, err)
	}
	if len(allErrors) > 0 {
		return fmt.Errorf("encountered %d errors: %v", len(allErrors), allErrors)
	}

	// Process new batches if any
	if len(newBatches) > 0 {
		log.Info().Int("new_batches", len(newBatches)).Msg("Processing additional batches")
		return r.processBatches(newBatches)
	}

	return nil
}

func (r *OpenRouteService) findUnsavedDistances(addressBatch []routeCacheModels.Address) []routeCacheModels.Address {
	unsavedSet := make(map[routeCacheModels.Address]bool)

	for i := 0; i < len(addressBatch); i++ {
		for j := i + 1; j < len(addressBatch); j++ {
			add, err := r.rp.GetDistanceCache(addressBatch[i], addressBatch[j])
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

// getDistancesForBatch fetches distances for a batch of addresses
func (r *OpenRouteService) getDistancesForBatch(startBatch, endBatch []routeCacheModels.Address) ([]entity.DistanceCache, error) {
	if len(startBatch) > 50 || len(endBatch) > 50 {
		return nil, fmt.Errorf("batch sizes exceed 50 locations")
	}

	// Create request body
	requestBody, err := createRequestBody(startBatch)
	if err != nil {
		return nil, err
	}

	// Set up HTTP request
	req, err := http.NewRequest("POST", OrsUrl, bytes.NewBuffer([]byte(requestBody)))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", ApiKey)
	req.Header.Set("units", "km")

	// Send HTTP request
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer func(Body io.ReadCloser) {
		if err := Body.Close(); err != nil {
			log.Error().Err(err).Msg("failed to close response body")
		}
	}(resp.Body)

	// Read response body
	var responseBody map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&responseBody); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	// Extract distances field
	distances, ok := responseBody["distances"].([]interface{})
	if !ok || len(distances) == 0 {
		return nil, fmt.Errorf("no distances returned from OpenRouteService")
	}

	// Process distances in parallel
	var results []entity.DistanceCache
	var mu sync.Mutex
	var wg sync.WaitGroup

	for i, fromAddress := range startBatch {
		wg.Add(1)
		go func(i int, fromAddress routeCacheModels.Address) {
			defer wg.Done()
			for j, toAddress := range endBatch {
				var distance float64

				if row, ok := distances[i].([]interface{}); ok && j < len(row) {
					if val, ok := row[j].(float64); ok {
						distance = val
					} else {
						distance = float64(1<<63 - 1) // Equivalent to Double.POSITIVE_INFINITY
					}
				} else {
					distance = float64(1<<63 - 1)
				}

				distanceResult := entity.DistanceCache{
					FromAddress: fromAddress,
					ToAddress:   toAddress,
					Distance:    distance,
				}

				mu.Lock()
				results = append(results, distanceResult)
				mu.Unlock()
			}
		}(i, fromAddress)
	}

	wg.Wait()
	return results, nil
}

func (r *OpenRouteService) cacheDistances(distances []entity.DistanceCache) error {
	var mu sync.Mutex
	var cacheBatch []entity.DistanceCache
	var wg sync.WaitGroup
	errs := make(chan error, len(distances))

	sem := make(chan struct{}, 16) // limit parallelism (tune between 8–32)

	for _, dc := range distances {
		wg.Add(1)
		go func(dc entity.DistanceCache) {
			defer wg.Done()
			sem <- struct{}{} // acquire slot
			defer func() { <-sem }()

			_, err := r.rp.GetDistanceCache(dc.FromAddress, dc.ToAddress)
			if errors.Is(err, badger.ErrKeyNotFound) {
				mu.Lock()
				cacheBatch = append(cacheBatch, dc)
				mu.Unlock()
			} else if err != nil {
				errs <- err
			}
		}(dc)
	}

	wg.Wait()
	close(errs)

	if len(cacheBatch) > 0 {
		if err := r.flushCacheBatch(cacheBatch); err != nil {
			return err
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("some distance cache lookups failed")
	}
	return nil
}

// createRequestBody generates the JSON request body for the ORS API
func createRequestBody(startBatch []routeCacheModels.Address) (string, error) {
	type RequestBody struct {
		Locations [][]float64 `json:"locations"`
		Metrics   []string    `json:"metrics"`
		Units     string      `json:"units"`
	}

	locations := make([][]float64, len(startBatch))

	for i, addr := range startBatch {
		// Assuming routeCacheModels.Address has Lat and Lon fields
		locations[i] = []float64{addr.Longitude, addr.Latitude} // ORS expects [lon, lat]
	}

	body := RequestBody{
		Locations: locations,
		Metrics:   []string{"distance"},
		Units:     "km",
	}

	data, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("failed to marshal request body: %w", err)
	}
	return string(data), nil
}

func (r *OpenRouteService) createOptimizedBatches(addresses []routeCacheModels.Address) [][]routeCacheModels.Address {
	var batches [][]routeCacheModels.Address
	for i := 0; i < len(addresses); i += maxBatchesCapacity {
		end := int(math.Min(float64(i+maxBatchesCapacity), float64(len(addresses))))
		batches = append(batches, addresses[i:end])
	}
	return batches
}

func (r *OpenRouteService) removeDuplicates(addresses []routeCacheModels.Address) []routeCacheModels.Address {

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

func (r *OpenRouteService) flushCacheBatch(batch []entity.DistanceCache) error {
	if err := r.rp.SaveDistanceCacheBatch(batch); err != nil {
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
