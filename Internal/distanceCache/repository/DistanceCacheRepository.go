package repository

import (
	"NovaRushOptimiseServer/Internal/db"
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/dgraph-io/badger/v4"
)

type DistanceCacheRepository struct {
	db *db.DB
}

func NewDistanceCacheRepository(d *db.DB) *DistanceCacheRepository {
	return &DistanceCacheRepository{db: d}
}

// SaveDistanceCache saves a single cache entry (kept for compatibility)
func (dcr *DistanceCacheRepository) SaveDistanceCache(dc entity.DistanceCache) error {
	return dcr.SaveDistanceCacheBatch([]entity.DistanceCache{dc})
}

// SaveDistanceCacheBatch saves multiple cache entries in one transaction
func (dcr *DistanceCacheRepository) SaveDistanceCacheBatch(caches []entity.DistanceCache) error {
	return dcr.db.Badger.Update(func(txn *badger.Txn) error {
		for _, dc := range caches {
			key := []byte(fmt.Sprintf("distance_cache:%s:%s",
				dc.FromAddress.AddressComplete,
				dc.ToAddress.AddressComplete))

			val, err := json.Marshal(dc)
			if err != nil {
				return fmt.Errorf("failed to marshal cache entry: %w", err)
			}

			if err := txn.Set(key, val); err != nil {
				return fmt.Errorf("failed to set key %s: %w", key, err)
			}
		}
		return nil
	})
}

func (dcr *DistanceCacheRepository) GetDistancesForAddresses(addresses []routeCacheModels.Address) ([]entity.DistanceCache, error) {
	if dcr == nil || dcr.db == nil || dcr.db.Badger == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var results []entity.DistanceCache
	if len(addresses) < 2 {
		return results, nil
	}

	err := dcr.db.Badger.View(func(txn *badger.Txn) error {
		for i := 0; i < len(addresses); i++ {
			for j := i + 1; j < len(addresses); j++ {
				from := addresses[i]
				to := addresses[j]

				if from.AddressComplete == "" || to.AddressComplete == "" {
					continue
				}

				key := []byte(fmt.Sprintf("distance_cache:%s:%s", from.AddressComplete, to.AddressComplete))
				item, err := txn.Get(key)
				if err != nil {
					if errors.Is(err, badger.ErrKeyNotFound) {
						continue
					}
					return fmt.Errorf("get failed: %w", err)
				}

				var raw []byte
				err = item.Value(func(v []byte) error {
					raw = make([]byte, len(v))
					copy(raw, v)
					return nil
				})
				if err != nil {
					return fmt.Errorf("failed to read value: %w", err)
				}

				if len(raw) == 0 {
					continue
				}

				var dc entity.DistanceCache
				if err := json.Unmarshal(raw, &dc); err != nil {
					return fmt.Errorf("failed to unmarshal: %w", err)
				}

				results = append(results, dc)
			}
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	return results, nil
}

func (dcr *DistanceCacheRepository) GetDistanceCache(fromAddress, toAddress routeCacheModels.Address) (entity.DistanceCache, error) {
	if dcr == nil || dcr.db == nil || dcr.db.Badger == nil {
		return entity.DistanceCache{}, fmt.Errorf("database not initialized")
	}

	if fromAddress.AddressComplete == "" || toAddress.AddressComplete == "" {
		return entity.DistanceCache{}, fmt.Errorf("invalid addresses")
	}

	key := []byte(fmt.Sprintf("distance_cache:%s:%s",
		fromAddress.AddressComplete,
		toAddress.AddressComplete,
	))

	var dc entity.DistanceCache
	var raw []byte

	err := dcr.db.Badger.View(func(txn *badger.Txn) error {
		item, err := txn.Get(key)

		if err != nil {
			return fmt.Errorf("get failed: %w", err)
		}

		//Copy the raw value outside Badger’s managed memory
		return item.Value(func(v []byte) error {
			raw = make([]byte, len(v))
			copy(raw, v)
			return nil
		})
	})

	if err != nil {
		return entity.DistanceCache{}, err
	}

	//unmarshal *outside* of Badger.View
	if len(raw) == 0 {
		return entity.DistanceCache{}, fmt.Errorf("no data found for key: %s", string(key))
	}

	if err := json.Unmarshal(raw, &dc); err != nil {
		return entity.DistanceCache{}, fmt.Errorf("failed to unmarshal: %w", err)
	}

	return dc, nil
}

func (dcr *DistanceCacheRepository) GenerateDistanceID() (int64, error) {
	var id int64
	err := dcr.db.Badger.Update(func(txn *badger.Txn) error {
		key := []byte("distance:counter")
		item, err := txn.Get(key)
		if errors.Is(err, badger.ErrKeyNotFound) {
			id = 1
		} else if err != nil {
			return err
		}
		err = item.Value(func(val []byte) error {
			id = int64(binary.BigEndian.Uint64(val)) + 1
			return nil
		})
		if err != nil {
			return err
		}
		return txn.Set(key, binary.BigEndian.AppendUint64(nil, uint64(id)))
	})
	if err != nil {
		return 0, fmt.Errorf("failed to generate distance ID: %w", err)
	}
	return id, nil
}

func (dcr *DistanceCacheRepository) DeleteDistanceCacheByFromAddress(fromAddress routeCacheModels.Address) error {
	if fromAddress.AddressComplete == "" {
		return fmt.Errorf("invalid addresses")
	}
	var idsToDelete []int64

	err := dcr.db.Badger.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchValues = false
		it := txn.NewIterator(opts)
		defer it.Close()

		prefix := []byte("distance_index:" + fromAddress.AddressComplete + ":")

		for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
			item := it.Item()
			err := item.Value(func(val []byte) error {
				id, err := strconv.ParseInt(string(val), 10, 64)
				if err != nil {
					return fmt.Errorf("failed to parse id: %w", err)
				}
				idsToDelete = append(idsToDelete, id)
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to scan index: %w", err)
	}

	return dcr.db.Badger.Update(func(txn *badger.Txn) error {
		for _, id := range idsToDelete {
			// Delete main entry
			key := []byte(fmt.Sprintf("distance_cache_id:%d", id))
			if err := txn.Delete(key); err != nil {
				return fmt.Errorf("failed to delete distance cache %d: %w", id, err)
			}
			// Delete index entry
			indexKey := []byte(fmt.Sprintf("distance_index:%s:", fromAddress.AddressComplete))
			it := txn.NewIterator(badger.DefaultIteratorOptions)
			for it.Seek(indexKey); it.ValidForPrefix(indexKey); it.Next() {
				item := it.Item()
				var indexID int64
				err := item.Value(func(val []byte) error {
					var err error
					indexID, err = strconv.ParseInt(string(val), 10, 64)
					return err
				})
				if err != nil {
					it.Close()
					return fmt.Errorf("failed to parse index id: %w", err)
				}
				if indexID == id {
					if err := txn.Delete(item.Key()); err != nil {
						it.Close()
						return fmt.Errorf("failed to delete index for id %d: %w", id, err)
					}
				}
			}
			it.Close()
		}
		return nil
	})
}
