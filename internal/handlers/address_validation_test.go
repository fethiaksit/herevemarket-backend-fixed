package handlers

import (
	"math"
	"testing"
)

func TestValidateCoordinates(t *testing.T) {
	lat := 41.0082
	lng := 28.9784
	zero := 0.0
	oob := 95.0
	nan := math.NaN()

	if _, ok := ValidateCoordinates(nil, nil); !ok {
		t.Fatal("nil coordinate pair should be valid for legacy addresses")
	}
	if _, ok := ValidateCoordinates(&lat, &lng); !ok {
		t.Fatal("valid Istanbul coordinates should pass")
	}
	if _, ok := ValidateCoordinates(&lat, nil); ok {
		t.Fatal("partial coordinates must be rejected")
	}
	if _, ok := ValidateCoordinates(&zero, &zero); ok {
		t.Fatal("(0, 0) coordinates must be rejected")
	}
	if _, ok := ValidateCoordinates(&oob, &lng); ok {
		t.Fatal("out-of-range latitude must be rejected")
	}
	if _, ok := ValidateCoordinates(&nan, &lng); ok {
		t.Fatal("NaN latitude must be rejected")
	}
}

func TestValidateDeliveryZone(t *testing.T) {
	open := DeliveryZonePolicy{Restricted: false}
	if _, ok := ValidateDeliveryZone("Ankara", "Çankaya", open); !ok {
		t.Fatal("unrestricted policy should allow all Turkish cities")
	}

	restricted := DeliveryZonePolicy{
		Restricted:       true,
		AllowedCities:    []string{"İstanbul"},
		AllowedDistricts: []string{"Kadıköy", "Üsküdar"},
	}

	if _, ok := ValidateDeliveryZone("Istanbul", "Kadikoy", restricted); !ok {
		t.Fatal("Turkish-normalized İstanbul/Kadıköy should be allowed")
	}
	if _, ok := ValidateDeliveryZone("Ankara", "Çankaya", restricted); ok {
		t.Fatal("Ankara should be rejected when only İstanbul is allowed")
	}
	if _, ok := ValidateDeliveryZone("İstanbul", "Beşiktaş", restricted); ok {
		t.Fatal("Beşiktaş should be rejected when only Kadıköy/Üsküdar are allowed")
	}
	if _, ok := ValidateDeliveryZone("", "", restricted); !ok {
		t.Fatal("legacy addresses without city/district fields should remain backwards-compatible")
	}
}
