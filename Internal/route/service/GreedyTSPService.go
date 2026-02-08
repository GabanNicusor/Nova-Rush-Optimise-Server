package service

import (
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/distanceCache/repository"
	"NovaRushOptimiseServer/Internal/enums"
	"NovaRushOptimiseServer/Internal/route/helpers"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"hash/fnv"
	"math"
	"sync"
)

const shardCount = 64

type cacheShard struct {
	mu    sync.RWMutex
	items map[string]map[string]float64
}

type GreedTSP struct {
	or  *RouteService
	ors *ORSService
	hm  *helpers.HelperMethods
	rp  *repository.DistanceCacheRepository
	oup *OptimiseByUserPreference

	shards [shardCount]*cacheShard
}

func NewGreedTSP(db *repository.DistanceCacheRepository, or *RouteService, ors *ORSService, hm *helpers.HelperMethods, oup *OptimiseByUserPreference) *GreedTSP {
	g := &GreedTSP{
		rp:  db,
		or:  or,
		ors: ors,
		hm:  hm,
		oup: oup,
	}

	for i := 0; i < shardCount; i++ {
		g.shards[i] = &cacheShard{
			items: make(map[string]map[string]float64),
		}
	}
	return g
}

func (r *GreedTSP) getShard(address string) *cacheShard {
	h := fnv.New32a()
	h.Write([]byte(address))
	return r.shards[h.Sum32()%shardCount]
}

func (r *GreedTSP) setDistance(from, to string, dist float64) {
	shard := r.getShard(from)
	shard.mu.Lock()
	if shard.items[from] == nil {
		shard.items[from] = make(map[string]float64)
	}
	shard.items[from][to] = dist
	shard.mu.Unlock()
}

func (r *GreedTSP) getDistance(from, to string) (float64, bool) {
	shard := r.getShard(from)
	shard.mu.RLock()
	defer shard.mu.RUnlock()
	if inner, ok := shard.items[from]; ok {
		dist, exists := inner[to]
		return dist, exists
	}
	return 0, false
}

func (r *GreedTSP) GreedyInitialSolution(addresses []routeCacheModels.Address, startingAddress routeCacheModels.Address) ([]routeCacheModels.Address, error) {
	allNodes := append([]routeCacheModels.Address{startingAddress}, addresses...)
	nonDuplicates := r.hm.RemoveDuplicates(allNodes)

	err := r.precomputeDistanceCache(nonDuplicates)
	if err != nil {
		return []routeCacheModels.Address{}, err
	}

	distanceCacheMap, err := r.rp.GetDistancesForAddresses(nonDuplicates)
	if err != nil {
		return []routeCacheModels.Address{}, err
	}

	finalRoute, leftAddresses, err := r.findNearestTowardEnd(startingAddress, nonDuplicates, distanceCacheMap)
	if err != nil {
		return []routeCacheModels.Address{}, err
	}

	if len(leftAddresses) > 0 {
		finalRouteWithoutLeftAddresses := r.hm.RemoveDuplicatesFromNewRoute(leftAddresses, finalRoute)
		return r.oup.OptimiseRouteByUserPreference(enums.Nearest, finalRouteWithoutLeftAddresses, leftAddresses), nil
	}

	return finalRoute, nil
}

func (r *GreedTSP) findNearestTowardEnd(startAddress routeCacheModels.Address, baseRoute []routeCacheModels.Address, distanceCache []entity.DistanceCache) ([]routeCacheModels.Address, []routeCacheModels.Address, error) {
	if len(baseRoute) == 0 {
		return []routeCacheModels.Address{}, []routeCacheModels.Address{}, nil
	}

	finalRoute := []routeCacheModels.Address{startAddress}
	added := make(map[string]bool)
	added[startAddress.AddressComplete] = true

	var uncached []routeCacheModels.Address
	targetLen := len(baseRoute)

	for len(finalRoute) < targetLen {
		current := finalRoute[len(finalRoute)-1]
		var bestNext routeCacheModels.Address
		var minDist = math.MaxFloat64
		found := false

		for _, candidate := range baseRoute {
			if added[candidate.AddressComplete] {
				continue
			}

			dist, ok := r.getDistance(current.AddressComplete, candidate.AddressComplete)

			if !ok {
				var errDist error
				dist, errDist = r.hm.GetDistanceFromMap(current, candidate, distanceCache)
				if errDist != nil {
					continue
				}
			}

			if dist < minDist {
				minDist = dist
				bestNext = candidate
				found = true
			}
		}

		if found {
			finalRoute = append(finalRoute, bestNext)
			added[bestNext.AddressComplete] = true
		} else {
			for _, addr := range baseRoute {
				if !added[addr.AddressComplete] {
					finalRoute = append(finalRoute, addr)
					added[addr.AddressComplete] = true
					uncached = append(uncached, addr)
				}
			}
			break
		}
	}

	return finalRoute, uncached, nil
}

func (r *GreedTSP) precomputeDistanceCache(addresses []routeCacheModels.Address) error {
	_, err := r.or.processAndCacheDistances(addresses)
	if err != nil {
		return err
	}

	size := len(addresses)
	var wg sync.WaitGroup
	var muLeft sync.Mutex
	var leftAddresses []routeCacheModels.Address

	for i := 0; i < size; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < size; j++ {
				if idx == j {
					continue
				}

				dc, err := r.rp.GetDistanceCache(addresses[idx], addresses[j])
				if err != nil {
					muLeft.Lock()
					leftAddresses = append(leftAddresses, addresses[idx])
					muLeft.Unlock()
					continue
				}

				r.setDistance(dc.FromAddress.AddressComplete, dc.ToAddress.AddressComplete, dc.Distance)
			}
		}(i)
	}

	wg.Wait()

	if len(leftAddresses) > 0 {
		_, _ = r.or.processAndCacheDistances(leftAddresses)
	}

	return nil
}
