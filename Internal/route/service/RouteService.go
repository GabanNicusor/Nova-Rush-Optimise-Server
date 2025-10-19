package service

import (
	"NovaRushOptimiseServer/Internal/db"
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/route/helpers"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"errors"
	"fmt"
	"sync"

	"github.com/dgraph-io/badger/v4"
	"github.com/rs/zerolog/log"
)

type RouteService struct {
	db  *db.DB
	rp  *repository.DistanceCacheRepository
	hp  *helpers.HelperMethods
	ors *ORSService
}

func NewRouteService(db *repository.DistanceCacheRepository, ors *ORSService, hp *helpers.HelperMethods) *RouteService {
	if db == nil {
		log.Fatal().Msg("Provided BadgerDB instance is nil")
	}
	return &RouteService{
		rp:  db,
		ors: ors,
		hp:  hp,
	}
}

func (r *RouteService) processAndCacheDistances(addressList []routeCacheModels.Address) ([]entity.DistanceCache, error) {
	// Create a list of unique coordinates from the Address objects
	//Tested
	uniqueAddresses := r.hp.RemoveDuplicates(addressList)

	//Tested
	startBatches := r.hp.CreateOptimizedBatches(uniqueAddresses)

	allDistCache, err := r.processBatches(startBatches)

	if err != nil {
		return nil, err
	}

	return allDistCache, nil
}

func (r *RouteService) processBatches(startBatches [][]routeCacheModels.Address) ([]entity.DistanceCache, error) {
	var allAddressCacheDistances []entity.DistanceCache
	currentBatches := startBatches

	for {
		var wg sync.WaitGroup
		var newBatches [][]routeCacheModels.Address
		var errChan = make(chan error, len(currentBatches))
		mu := sync.Mutex{} // For thread-safe appending

		for i, batch := range currentBatches {
			if len(batch) > 0 && len(batch) <= 50 {
				wg.Add(1)
				go func(index int, startBatch []routeCacheModels.Address) {
					defer wg.Done()

					unsavedAddresses := r.hp.FindUnsavedDistances(startBatch)

					if len(unsavedAddresses) > 0 {
						mu.Lock()
						newBatches = append(newBatches, unsavedAddresses)
						mu.Unlock()

						distances, err := r.ors.GetDistancesForBatch(unsavedAddresses, unsavedAddresses)
						if err != nil {
							log.Error().Int("batch_index", index).Err(err).Msg("Error fetching distances")
							errChan <- err
							return
						}
						mu.Lock()
						allAddressCacheDistances = append(allAddressCacheDistances, distances...)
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
			return nil, fmt.Errorf("encountered %d errors: %v", len(allErrors), allErrors)
		}

		// Check if there are new batches to process
		if len(newBatches) == 0 {
			break
		}

		currentBatches = newBatches
	}

	return allAddressCacheDistances, nil
}

func (r *RouteService) cacheDistances(distances []entity.DistanceCache) error {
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
		if err := r.hp.FlushCacheBatch(cacheBatch); err != nil {
			return err
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("some distance cache lookups failed")
	}
	return nil
}
