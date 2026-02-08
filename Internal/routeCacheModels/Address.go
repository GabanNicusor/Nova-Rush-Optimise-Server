package routeCacheModels

type Address struct {
	Id              string  `json:"id"`
	CreatedAt       string  `json:"createdAt"`
	AddressComplete string  `json:"address_complete"`
	Latitude        float64 `json:"latitude"`
	Longitude       float64 `json:"longitude"`
}
