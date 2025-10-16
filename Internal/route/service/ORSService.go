package service

import (
	"NovaRushOptimiseServer/Internal/distanceCache/entity"
	"NovaRushOptimiseServer/Internal/routeCacheModels"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sync"

	"github.com/rs/zerolog/log"
)

var (
	ApiKey       = "5b3ce3597851110001cf6248c7e0fa71833e4efc9548c0d2cdc0f45d"
	OrsMatrixUrl = "https://api.openrouteservice.org/v2/matrix/driving-car"
	OrsDistUrl   = "https://api.openrouteservice.org/v2/directions/driving-car"
)

type ORSService struct{}

func NewORSService() *ORSService {
	return &ORSService{}
}

func (ors *ORSService) GetDistancesForBatch(startBatch, endBatch []routeCacheModels.Address) ([]entity.DistanceCache, error) {
	if len(startBatch) > 50 || len(endBatch) > 50 {
		return nil, fmt.Errorf("batch sizes exceed 50 locations")
	}

	// Create request body
	requestBody, err := ors.createRequestBody(startBatch)
	if err != nil {
		return nil, err
	}

	// Set up HTTP request
	req, err := http.NewRequest("POST", OrsMatrixUrl, bytes.NewBuffer([]byte(requestBody)))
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

func (ors *ORSService) createRequestBody(startBatch []routeCacheModels.Address) (string, error) {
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

type ORSResponse struct {
	Routes []struct {
		Summary struct {
			Distance float64 `json:"distance"` // meters
			Duration float64 `json:"duration"` // seconds
		} `json:"summary"`
	} `json:"routes"`
}

func (ors *ORSService) GetDistanceBetweenTwoAddresses(from, to routeCacheModels.Address) (entity.DistanceCache, error) {
	body := map[string]interface{}{
		"coordinates": [][]float64{
			{from.Longitude, from.Latitude},
			{to.Longitude, to.Latitude},
		},
	}

	data, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", OrsDistUrl, bytes.NewBuffer(data))
	if err != nil {
		return entity.DistanceCache{}, err
	}

	req.Header.Set("Authorization", ApiKey)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return entity.DistanceCache{}, err
	}
	defer func(Body io.ReadCloser) {
		err := Body.Close()
		if err != nil {
			log.Error().Err(err).Msg("failed to close response body")
		}
	}(resp.Body)

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return entity.DistanceCache{}, fmt.Errorf("ORS API error %d: %s", resp.StatusCode, string(b))
	}

	var orsResp ORSResponse
	if err := json.NewDecoder(resp.Body).Decode(&orsResp); err != nil {
		return entity.DistanceCache{}, err
	}

	if len(orsResp.Routes) == 0 {
		return entity.DistanceCache{}, fmt.Errorf("no routes found")
	}

	distanceKm := math.Round(orsResp.Routes[0].Summary.Distance/1000*100) / 100

	return entity.DistanceCache{
		FromAddress: from,
		ToAddress:   to,
		Distance:    distanceKm, // meters
	}, nil
}

func (ors *ORSService) createRequestBodyTwoAddresses(from, to routeCacheModels.Address) (string, error) {
	type RequestBody struct {
		Locations [][]float64 `json:"locations"`
		Metrics   []string    `json:"metrics"`
		Units     string      `json:"units"`
	}

	body := RequestBody{
		Locations: [][]float64{
			{from.Longitude, from.Latitude}, // [lon, lat]
			{to.Longitude, to.Latitude},
		},
		Metrics: []string{"distance"},
		Units:   "km", // meters — correct unit
	}

	data, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("failed to marshal request body: %w", err)
	}
	return string(data), nil
}
