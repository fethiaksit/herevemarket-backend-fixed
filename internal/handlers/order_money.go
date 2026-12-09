package handlers

import (
	"errors"
	"math"
	"math/big"
	"strconv"
)

// Matches the ERP NUMERIC(12,2) range. Arithmetic uses integer kuruş;
// float64 is retained only at the legacy Mongo/JSON compatibility boundary.
const maxOrderCents int64 = 999999999999

func orderPriceCents(price float64) (int64, error) {
	if math.IsNaN(price) || math.IsInf(price, 0) || price <= 0 {
		return 0, errors.New("invalid stored price")
	}
	value, ok := new(big.Rat).SetString(strconv.FormatFloat(price, 'f', -1, 64))
	if !ok {
		return 0, errors.New("invalid stored price")
	}
	value.Mul(value, big.NewRat(100, 1))
	if !value.IsInt() || !value.Num().IsInt64() {
		return 0, errors.New("stored price must have at most two decimal places")
	}
	cents := value.Num().Int64()
	if cents <= 0 || cents > maxOrderCents {
		return 0, errors.New("stored price exceeds money range")
	}
	return cents, nil
}
