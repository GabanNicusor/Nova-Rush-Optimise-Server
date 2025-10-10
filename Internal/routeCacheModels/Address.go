package routeCacheModels

type Address struct {
	AddressComplete string  `json:"address_complete"`
	Latitude        float64 `json:"latitude"`
	Longitude       float64 `json:"longitude"`
}
