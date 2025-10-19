package routeCacheModels

type DistanceRatioTriplet struct {
	DistanceAB       float64 `json:"distance_ab"`
	AnchorAToNewStop float64 `json:"anchor_a_to_new_stop"`
	NewStopToAnchorB float64 `json:"new_stop_to_anchor_b"`
}
