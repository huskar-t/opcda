package com

import (
	"fmt"
	"math"
	"time"
)

const ONETHOUSANDMILLISECONDS = 0.0000115740740740
const OneMilliSecond = ONETHOUSANDMILLISECONDS / 1000

const (
	millisecondsPerDay = 24 * 60 * 60 * 1000
	minVariantDate     = -657435
	maxVariantDate     = 2958466
)

var variantDateEpoch = time.Date(1899, time.December, 30, 0, 0, 0, 0, time.UTC).UnixMilli()

// GetVariantDate converts an OLE Automation DATE to a UTC time rounded to
// the nearest millisecond.
func GetVariantDate(value uint64) (time.Time, error) {
	raw := math.Float64frombits(value)
	if raw > minVariantDate && raw < maxVariantDate {
		milliseconds := int64(math.Round(raw * millisecondsPerDay))
		if milliseconds < 0 {
			// The fractional part is the positive time of day, even for negative dates.
			milliseconds -= 2 * (milliseconds % millisecondsPerDay)
		}
		date := time.UnixMilli(variantDateEpoch + milliseconds).UTC()
		if year := date.Year(); year >= 100 && year <= 9999 {
			return date, nil
		}
	}
	return time.Now(), fmt.Errorf("invalid OLE Automation DATE: %g", raw)
}

// TimeToVariantDate encodes a time in UTC with millisecond precision.
func TimeToVariantDate(t time.Time) (uint64, error) {
	t = t.UTC()
	if year := t.Year(); year < 100 || year > 9999 {
		return 0, fmt.Errorf("year %d is outside the range of a COM DATE", year)
	}
	milliseconds := t.UnixMilli() - variantDateEpoch
	if milliseconds < 0 {
		// Subtract the time of day from midnight on dates before the epoch.
		if fraction := milliseconds % millisecondsPerDay; fraction != 0 {
			milliseconds -= 2 * (millisecondsPerDay + fraction)
		}
	}
	return math.Float64bits(float64(milliseconds) / millisecondsPerDay), nil
}
