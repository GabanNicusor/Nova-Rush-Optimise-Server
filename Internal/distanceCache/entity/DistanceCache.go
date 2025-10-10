package entity

import (
	"NovaRushOptimiseServer/Internal/routeCacheModels"
)

type DistanceCache struct {
	FromAddress routeCacheModels.Address `json:"from_address"`
	ToAddress   routeCacheModels.Address `json:"to_address"`
	Distance    float64                  `json:"distance"`
}
