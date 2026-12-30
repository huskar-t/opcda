package com

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestVariantDateEncoding(t *testing.T) {
	for _, tc := range []struct {
		name string
		date time.Time
		want float64
	}{
		{"before epoch with milliseconds", dateUTC(1899, 12, 29, 6, 0, 0, 500), -1.25 - 0.5/86400},
		{"before epoch just after midnight", dateUTC(1899, 12, 29, 0, 0, 0, 1), -1 - 1.0/86400000},
		{"before epoch just before midnight", dateUTC(1899, 12, 29, 23, 59, 59, 999), -2 + 1.0/86400000},
		{"epoch afternoon", dateUTC(1899, 12, 30, 12, 0, 0, 500), 0.5 + 0.5/86400},
		{"after epoch", dateUTC(1900, 1, 1, 6, 0, 0, 500), 2.25 + 0.5/86400},
		{"minimum", dateUTC(100, 1, 1, 0, 0, 0, 0), -657434},
		{"maximum", dateUTC(9999, 12, 31, 23, 59, 59, 999), 2958466 - 1.0/86400000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := TimeToVariantDate(tc.date)
			require.NoError(t, err)
			require.Equal(t, math.Float64bits(tc.want), raw)
		})
	}
}

func TestVariantDateDecoding(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  float64
		want time.Time
	}{
		{"before epoch with milliseconds", -1.25 - 0.5/86400, dateUTC(1899, 12, 29, 6, 0, 0, 500)},
		{"before epoch just after midnight", -1 - 1.0/86400000, dateUTC(1899, 12, 29, 0, 0, 0, 1)},
		{"before epoch just before midnight", -2 + 1.0/86400000, dateUTC(1899, 12, 29, 23, 59, 59, 999)},
		{"negative epoch fraction", -0.5, dateUTC(1899, 12, 30, 12, 0, 0, 0)},
		{"positive epoch fraction", 0.5, dateUTC(1899, 12, 30, 12, 0, 0, 0)},
		{"epoch", 0, dateUTC(1899, 12, 30, 0, 0, 0, 0)},
		{"after epoch", 2.25 + 0.5/86400, dateUTC(1900, 1, 1, 6, 0, 0, 500)},
		{"minimum", -657434, dateUTC(100, 1, 1, 0, 0, 0, 0)},
		{"maximum", 2958466 - 1.0/86400000, dateUTC(9999, 12, 31, 23, 59, 59, 999)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			date, err := GetVariantDate(math.Float64bits(tc.raw))
			require.NoError(t, err)
			require.Equal(t, tc.want, date)
		})
	}
}

func TestVariantDateRejectsInvalidInputs(t *testing.T) {
	for _, raw := range []float64{math.NaN(), math.Inf(-1), math.Inf(1), -657435, 2958466} {
		_, err := GetVariantDate(math.Float64bits(raw))
		require.Error(t, err, "raw DATE %v", raw)
	}

	for _, year := range []int{99, 10000, 65636} {
		_, err := TimeToVariantDate(dateUTC(year, 1, 1, 0, 0, 0, 0))
		require.Error(t, err, "year %d", year)
	}
}

func dateUTC(year int, month time.Month, day, hour, minute, second, millisecond int) time.Time {
	return time.Date(year, month, day, hour, minute, second, millisecond*int(time.Millisecond), time.UTC)
}
