// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package gas

import (
	"fmt"
	"math"
	"testing"

	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"
)

var calculatePriceTests = []struct {
	minPrice                 Price
	excess                   Gas
	excessConversionConstant Gas
	expected                 Price
}{
	{
		minPrice:                 1,
		excess:                   0,
		excessConversionConstant: 1,
		expected:                 1,
	},
	{
		minPrice:                 1,
		excess:                   1,
		excessConversionConstant: 1,
		expected:                 2,
	},
	{
		minPrice:                 1,
		excess:                   2,
		excessConversionConstant: 1,
		expected:                 6,
	},
	{
		minPrice:                 1,
		excess:                   10_000,
		excessConversionConstant: 10_000,
		expected:                 2,
	},
	{
		minPrice:                 1,
		excess:                   1_000_000,
		excessConversionConstant: 10_000,
		expected:                 math.MaxUint64,
	},
	{
		minPrice:                 10,
		excess:                   10_000_000,
		excessConversionConstant: 1_000_000,
		expected:                 220_264,
	},
	{
		minPrice:                 math.MaxUint64,
		excess:                   math.MaxUint64,
		excessConversionConstant: 1,
		expected:                 math.MaxUint64,
	},
	{
		minPrice:                 math.MaxUint32,
		excess:                   1,
		excessConversionConstant: 1,
		expected:                 11_674_931_546,
	},
	{
		minPrice:                 6_786_177_901_268_885_274, // ~ MaxUint64 / e
		excess:                   1,
		excessConversionConstant: 1,
		expected:                 math.MaxUint64 - 11,
	},
	{
		minPrice:                 6_786_177_901_268_885_274, // ~ MaxUint64 / e
		excess:                   math.MaxUint64,
		excessConversionConstant: math.MaxUint64,
		expected:                 math.MaxUint64 - 1,
	},
}

func Test_Gas_Cost(t *testing.T) {
	require := require.New(t)

	const (
		gas      Gas    = 40
		price    Price  = 100
		expected uint64 = 4000
	)
	actual, err := gas.Cost(price)
	require.NoError(err)
	require.Equal(expected, actual)
}

func Test_Gas_AddOverTime(t *testing.T) {
	tests := []struct {
		initial      Gas
		gasPerSecond Gas
		seconds      uint64
		expected     Gas
	}{
		{
			initial:      5,
			gasPerSecond: 1,
			seconds:      2,
			expected:     7,
		},
		{
			initial:      5,
			gasPerSecond: math.MaxUint64,
			seconds:      2,
			expected:     math.MaxUint64,
		},
		{
			initial:      math.MaxUint64,
			gasPerSecond: 1,
			seconds:      2,
			expected:     math.MaxUint64,
		},
		{
			initial:      math.MaxUint64,
			gasPerSecond: math.MaxUint64,
			seconds:      math.MaxUint64,
			expected:     math.MaxUint64,
		},
	}
	for _, test := range tests {
		t.Run(fmt.Sprintf("%d+%d*%d=%d", test.initial, test.gasPerSecond, test.seconds, test.expected), func(t *testing.T) {
			actual := test.initial.AddOverTime(test.gasPerSecond, test.seconds)
			require.Equal(t, test.expected, actual)
		})
	}
}

func Test_Gas_SubOverTime(t *testing.T) {
	tests := []struct {
		initial      Gas
		gasPerSecond Gas
		seconds      uint64
		expected     Gas
	}{
		{
			initial:      5,
			gasPerSecond: 1,
			seconds:      2,
			expected:     3,
		},
		{
			initial:      5,
			gasPerSecond: math.MaxUint64,
			seconds:      2,
			expected:     0,
		},
		{
			initial:      1,
			gasPerSecond: 1,
			seconds:      2,
			expected:     0,
		},
		{
			initial:      math.MaxUint64,
			gasPerSecond: math.MaxUint64,
			seconds:      math.MaxUint64,
			expected:     0,
		},
	}
	for _, test := range tests {
		t.Run(fmt.Sprintf("%d-%d*%d=%d", test.initial, test.gasPerSecond, test.seconds, test.expected), func(t *testing.T) {
			actual := test.initial.SubOverTime(test.gasPerSecond, test.seconds)
			require.Equal(t, test.expected, actual)
		})
	}
}

func Test_Gas_MulUint256(t *testing.T) {
	tests := []struct {
		name string
		a, b Gas
		want *uint256.Int
	}{
		{
			name: "zero",
			a:    0,
			b:    math.MaxUint64,
			want: uint256.NewInt(0),
		},
		{
			name: "fits_in_uint64",
			a:    1 << 31,
			b:    1 << 32,
			want: uint256.NewInt(1 << 63),
		},
		{
			name: "exceeds_uint64",
			a:    1 << 32,
			b:    1 << 32,
			want: uint256.MustFromHex("0x10000000000000000"),
		},
		{
			name: "max_uint64_squared",
			a:    math.MaxUint64,
			b:    math.MaxUint64,
			want: uint256.MustFromHex("0xfffffffffffffffe0000000000000001"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.a.MulUint256(tt.b)
			require.Equal(t, tt.want, &got)
		})
	}
}

func Test_CalculatePrice(t *testing.T) {
	for _, test := range calculatePriceTests {
		t.Run(fmt.Sprintf("%d*e^(%d/%d)=%d", test.minPrice, test.excess, test.excessConversionConstant, test.expected), func(t *testing.T) {
			actual := CalculatePrice(test.minPrice, test.excess, test.excessConversionConstant)
			require.Equal(t, test.expected, actual)
		})
	}
}

func Test_CalculatePriceUint256(t *testing.T) {
	tests := []struct {
		name                     string
		minPrice                 Price
		excess                   Gas
		excessConversionConstant uint256.Int
		want                     Price
	}{
		{
			name:                     "max_uint64_plus_1",
			minPrice:                 1_000_000_000,
			excess:                   math.MaxUint64,
			excessConversionConstant: Gas(1 << 32).MulUint256(1 << 32),
			want:                     2_718_281_828, // floor(1e9 * e^(MaxUint64/(MaxUint64+1)))
		},
		{
			name:                     "2x_max_uint64",
			minPrice:                 10,
			excess:                   math.MaxUint64,
			excessConversionConstant: Gas(2).MulUint256(math.MaxUint64),
			want:                     16, // floor(10 * e^0.5)
		},
		{
			name:                     "max_uint64_squared_large_min_price",
			minPrice:                 math.MaxUint64 - 1,
			excess:                   math.MaxUint64,
			excessConversionConstant: Gas(math.MaxUint64).MulUint256(math.MaxUint64),
			want:                     math.MaxUint64 - 1,
		},
		{
			name:                     "overflow_returns_max_uint64",
			minPrice:                 math.MaxUint64,
			excess:                   math.MaxUint64,
			excessConversionConstant: Gas(2).MulUint256(math.MaxUint64),
			want:                     math.MaxUint64,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CalculatePriceUint256(tt.minPrice, tt.excess, &tt.excessConversionConstant)
			require.Equal(t, tt.want, got)
		})
	}
}

// FuzzCalculatePriceUint256 checks that widening the excess
// conversion constant to a uint256 doesn't change the price for constants that
// fit in a uint64.
func FuzzCalculatePriceUint256(f *testing.F) {
	for _, test := range calculatePriceTests {
		f.Add(uint64(test.minPrice), uint64(test.excess), uint64(test.excessConversionConstant))
	}
	f.Fuzz(func(t *testing.T, minPrice, excess, excessConversionConstant uint64) {
		if excessConversionConstant == 0 {
			t.Skip("excess conversion constant must be non-zero")
		}
		want := CalculatePrice(Price(minPrice), Gas(excess), Gas(excessConversionConstant))
		got := CalculatePriceUint256(Price(minPrice), Gas(excess), uint256.NewInt(excessConversionConstant))
		require.Equal(t, want, got)
	})
}

func Benchmark_CalculatePrice(b *testing.B) {
	for _, test := range calculatePriceTests {
		b.Run(fmt.Sprintf("%d*e^(%d/%d)=%d", test.minPrice, test.excess, test.excessConversionConstant, test.expected), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				CalculatePrice(test.minPrice, test.excess, test.excessConversionConstant)
			}
		})
	}
}
