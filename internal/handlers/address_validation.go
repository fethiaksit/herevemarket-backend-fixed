package handlers

import (
	"fmt"
	"math"
	"net/http"
	"os"
	"strings"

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
