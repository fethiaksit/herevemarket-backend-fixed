package handlers

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// DeliveryZonePolicy defines optional backend-enforced service areas.
// Configured via ALLOWED_DELIVERY_CITIES and ALLOWED_DELIVERY_DISTRICTS env vars.
// If unset, existing behavior remains open without restricting unauthorized regions.
type DeliveryZonePolicy struct {
	Restricted       bool     `json:"restricted"`
	AllowedCities    []string `json:"allowedCities"`
	AllowedDistricts []string `json:"allowedDistricts"`
	Message          string   `json:"message,omitempty"`
}

func normalizeTRText(s string) string {
	r := strings.NewReplacer(
		"İ", "i",
		"I", "i",
		"ı", "i",
		"Ğ", "g",
		"ğ", "g",
		"Ü", "u",
		"ü", "u",
		"Ş", "s",
		"ş", "s",
		"Ö", "o",
		"ö", "o",
		"Ç", "c",
		"ç", "c",
	)
	return strings.ToLower(strings.TrimSpace(r.Replace(s)))
}

func splitCSVEnv(envKey string) []string {
	raw := strings.TrimSpace(os.Getenv(envKey))
	if raw == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func LoadDeliveryZonePolicyFromEnv() DeliveryZonePolicy {
	cities := splitCSVEnv("ALLOWED_DELIVERY_CITIES")
	districts := splitCSVEnv("ALLOWED_DELIVERY_DISTRICTS")
	restricted := len(cities) > 0 || len(districts) > 0
	return DeliveryZonePolicy{
		Restricted:       restricted,
		AllowedCities:    cities,
		AllowedDistricts: districts,
	}
}

// ValidateCoordinates validates optional numeric latitude/longitude pairs.
// Both nil is valid (backwards-compatible with legacy addresses without coordinates).
func ValidateCoordinates(lat, lng *float64) (string, bool) {
	if lat == nil && lng == nil {
		return "", true
	}
	if lat == nil || lng == nil {
		return "Enlem ve boylam birlikte gönderilmelidir.", false
	}
	if math.IsNaN(*lat) || math.IsInf(*lat, 0) || math.IsNaN(*lng) || math.IsInf(*lng, 0) {
		return "Geçersiz koordinat değeri.", false
	}
	if *lat < -90 || *lat > 90 || *lng < -180 || *lng > 180 {
		return "Koordinatlar geçerli sınırlar dışındadır.", false
	}
	if *lat == 0 && *lng == 0 {
		return "Geçersiz konum koordinatı (0, 0).", false
	}
	return "", true
}

// ValidateDeliveryZone enforces configured service areas if ALLOWED_DELIVERY_CITIES/DISTRICTS are set.
func ValidateDeliveryZone(city, district string, policy DeliveryZonePolicy) (string, bool) {
	if !policy.Restricted {
		return "", true
	}

	normCity := normalizeTRText(city)
	normDistrict := normalizeTRText(district)

	if len(policy.AllowedCities) > 0 && normCity != "" {
		allowed := false
		for _, c := range policy.AllowedCities {
			if normalizeTRText(c) == normCity {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Sprintf("Seçtiğiniz il (%s) şu an teslimat bölgemiz dışındadır.", strings.TrimSpace(city)), false
		}
	}

	if len(policy.AllowedDistricts) > 0 && normDistrict != "" {
		allowed := false
		for _, d := range policy.AllowedDistricts {
			if normalizeTRText(d) == normDistrict {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Sprintf("Seçtiğiniz ilçe (%s) şu an teslimat bölgemiz dışındadır.", strings.TrimSpace(district)), false
		}
	}

	return "", true
}

// GetDeliveryZones exposes the active backend delivery zone policy to mobile clients.
func GetDeliveryZones() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, LoadDeliveryZonePolicyFromEnv())
	}
}

func googleMapsServerKey() string {
	return strings.TrimSpace(os.Getenv("GOOGLE_MAPS_API_KEY"))
}

// MapsAutocomplete proxies Google Places Autocomplete using server-side GOOGLE_MAPS_API_KEY.
func MapsAutocomplete() gin.HandlerFunc {
	httpClient := &http.Client{Timeout: 6 * time.Second}
	return func(c *gin.Context) {
		apiKey := googleMapsServerKey()
		if apiKey == "" {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error":   "GOOGLE_MAPS_UNCONFIGURED",
				"message": "Sunucuda Google Maps API anahtarı yapılandırılmamış.",
			})
			return
		}

		q := strings.TrimSpace(c.Query("q"))
		if len(q) < 3 {
			c.JSON(http.StatusOK, gin.H{"predictions": []gin.H{}})
			return
		}

		params := url.Values{}
		params.Set("input", q)
		params.Set("language", "tr")
		params.Set("components", "country:tr")
		params.Set("key", apiKey)

		if latStr, lngStr := strings.TrimSpace(c.Query("lat")), strings.TrimSpace(c.Query("lng")); latStr != "" && lngStr != "" {
			if lat, err1 := strconv.ParseFloat(latStr, 64); err1 == nil {
				if lng, err2 := strconv.ParseFloat(lngStr, 64); err2 == nil {
					params.Set("location", fmt.Sprintf("%.6f,%.6f", lat, lng))
					params.Set("radius", "30000")
				}
			}
		}

		endpoint := "https://maps.googleapis.com/maps/api/place/autocomplete/json?" + params.Encode()
		resp, err := httpClient.Get(endpoint)
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "MAPS_UPSTREAM_ERROR", "message": "Adres önerileri alınamadı."})
			return
		}
		defer resp.Body.Close()

		var parsed struct {
			Status      string `json:"status"`
			Predictions []struct {
				PlaceID              string `json:"place_id"`
				Description          string `json:"description"`
				StructuredFormatting struct {
					MainText      string `json:"main_text"`
					SecondaryText string `json:"secondary_text"`
				} `json:"structured_formatting"`
			} `json:"predictions"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "MAPS_PARSE_ERROR", "message": "Adres önerileri işlenemedi."})
			return
		}

		out := make([]gin.H, 0, len(parsed.Predictions))
		for _, p := range parsed.Predictions {
			out = append(out, gin.H{
				"placeId":       p.PlaceID,
				"description":   p.Description,
				"mainText":      p.StructuredFormatting.MainText,
				"secondaryText": p.StructuredFormatting.SecondaryText,
			})
		}
		c.JSON(http.StatusOK, gin.H{"predictions": out})
	}
}

type googleAddressComponent struct {
	LongName string   `json:"long_name"`
	Types    []string `json:"types"`
}

func extractGoogleTurkishAddressParts(components []googleAddressComponent) (city, district, neighborhood, street, buildingNo string) {
	for _, comp := range components {
		for _, t := range comp.Types {
			switch t {
			case "administrative_area_level_1":
				if city == "" {
					city = comp.LongName
				}
			case "administrative_area_level_2":
				if district == "" {
					district = comp.LongName
				}
			case "administrative_area_level_4", "sublocality_level_1", "neighborhood":
				if neighborhood == "" {
					neighborhood = comp.LongName
				}
			case "route":
				if street == "" {
					street = comp.LongName
				}
			case "street_number":
				if buildingNo == "" {
					buildingNo = comp.LongName
				}
			}
		}
	}
	return
}

// MapsPlaceDetails resolves a Google Place ID into coordinates and Turkish address parts.
func MapsPlaceDetails() gin.HandlerFunc {
	httpClient := &http.Client{Timeout: 6 * time.Second}
	return func(c *gin.Context) {
		apiKey := googleMapsServerKey()
		if apiKey == "" {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error":   "GOOGLE_MAPS_UNCONFIGURED",
				"message": "Sunucuda Google Maps API anahtarı yapılandırılmamış.",
			})
			return
		}

		placeID := strings.TrimSpace(c.Query("placeId"))
		if placeID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "placeId zorunludur."})
			return
		}

		params := url.Values{}
		params.Set("place_id", placeID)
		params.Set("language", "tr")
		params.Set("fields", "formatted_address,geometry,address_component")
		params.Set("key", apiKey)

		resp, err := httpClient.Get("https://maps.googleapis.com/maps/api/place/details/json?" + params.Encode())
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "MAPS_UPSTREAM_ERROR", "message": "Yer bilgisi alınamadı."})
			return
		}
		defer resp.Body.Close()

		var parsed struct {
			Result struct {
				FormattedAddress  string                   `json:"formatted_address"`
				AddressComponents []googleAddressComponent `json:"address_components"`
				Geometry          struct {
					Location struct {
						Lat float64 `json:"lat"`
						Lng float64 `json:"lng"`
					} `json:"location"`
				} `json:"geometry"`
			} `json:"result"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "MAPS_PARSE_ERROR", "message": "Yer bilgisi işlenemedi."})
			return
		}

		city, district, neighborhood, street, buildingNo := extractGoogleTurkishAddressParts(parsed.Result.AddressComponents)
		c.JSON(http.StatusOK, gin.H{
			"latitude":         parsed.Result.Geometry.Location.Lat,
			"longitude":        parsed.Result.Geometry.Location.Lng,
			"city":             city,
			"district":         district,
			"neighborhood":     neighborhood,
			"street":           street,
			"buildingNo":       buildingNo,
			"formattedAddress": parsed.Result.FormattedAddress,
		})
	}
}

// MapsReverseGeocode proxies Google Geocoding API using server-side GOOGLE_MAPS_API_KEY.
func MapsReverseGeocode() gin.HandlerFunc {
	httpClient := &http.Client{Timeout: 6 * time.Second}
	return func(c *gin.Context) {
		apiKey := googleMapsServerKey()
		if apiKey == "" {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error":   "GOOGLE_MAPS_UNCONFIGURED",
				"message": "Sunucuda Google Maps API anahtarı yapılandırılmamış.",
			})
			return
		}

		lat, err1 := strconv.ParseFloat(strings.TrimSpace(c.Query("lat")), 64)
		lng, err2 := strconv.ParseFloat(strings.TrimSpace(c.Query("lng")), 64)
		if err1 != nil || err2 != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": "Geçersiz koordinat."})
			return
		}
		if msg, ok := ValidateCoordinates(&lat, &lng); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "VALIDATION_ERROR", "message": msg})
			return
		}

		params := url.Values{}
		params.Set("latlng", fmt.Sprintf("%.6f,%.6f", lat, lng))
		params.Set("language", "tr")
		params.Set("key", apiKey)

		resp, err := httpClient.Get("https://maps.googleapis.com/maps/api/geocode/json?" + params.Encode())
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "MAPS_UPSTREAM_ERROR", "message": "Konum adresi çözümlenemedi."})
			return
		}
		defer resp.Body.Close()

		var parsed struct {
			Results []struct {
				FormattedAddress  string                   `json:"formatted_address"`
				AddressComponents []googleAddressComponent `json:"address_components"`
			} `json:"results"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil || len(parsed.Results) == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "NOT_FOUND", "message": "Bu koordinat için adres bulunamadı."})
			return
		}

		top := parsed.Results[0]
		city, district, neighborhood, street, buildingNo := extractGoogleTurkishAddressParts(top.AddressComponents)
		c.JSON(http.StatusOK, gin.H{
			"latitude":         lat,
			"longitude":        lng,
			"city":             city,
			"district":         district,
			"neighborhood":     neighborhood,
			"street":           street,
			"buildingNo":       buildingNo,
			"formattedAddress": top.FormattedAddress,
		})
	}
}
