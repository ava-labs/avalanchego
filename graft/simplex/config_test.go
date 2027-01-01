// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/simplex/simplex"
)

func TestParameterConfigVerify(t *testing.T) {
	tests := []struct {
		name          string
		params        ParameterConfig
		expectedError error
	}{
		{
			name: "valid",
			params: ParameterConfig{
				MaxNetworkDelay: time.Second,
			},
		},
		{
			name:   "zero MaxNetworkDelay is valid",
			params: ParameterConfig{},
		},
		{
			name: "negative MaxNetworkDelay",
			params: ParameterConfig{
				MaxNetworkDelay: -time.Second,
			},
			expectedError: ErrInvalidParameters,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.params.Verify()
			require.ErrorIs(t, err, test.expectedError)
		})
	}
}

func TestParameterConfigSetDefaults(t *testing.T) {
	tests := []struct {
		name     string
		input    ParameterConfig
		expected ParameterConfig
	}{
		{
			name:  "all zero fields filled from defaults",
			input: ParameterConfig{},
			expected: ParameterConfig{
				MaxNetworkDelay:      DefaultMaxNetworkDelay,
				MaxRoundWindow:       simplex.DefaultMaxRoundWindow,
				MaxBlacklistedRounds: simplex.DefaultMaxBlacklistedRounds,
				WALGCInterval:        DefaultWALGCInterval,
			},
		},
		{
			name: "all non-zero fields preserved",
			input: ParameterConfig{
				WALMaxSizeBytes:      1024,
				MaxNetworkDelay:      DefaultMaxNetworkDelay + time.Second,
				MaxRoundWindow:       simplex.DefaultMaxRoundWindow + 1,
				MaxBlacklistedRounds: simplex.DefaultMaxBlacklistedRounds + 1,
				WALGCInterval:        DefaultWALGCInterval + 1,
			},
			expected: ParameterConfig{
				WALMaxSizeBytes:      1024,
				MaxNetworkDelay:      DefaultMaxNetworkDelay + time.Second,
				MaxRoundWindow:       simplex.DefaultMaxRoundWindow + 1,
				MaxBlacklistedRounds: simplex.DefaultMaxBlacklistedRounds + 1,
				WALGCInterval:        DefaultWALGCInterval + 1,
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			params := test.input
			params.setDefaults()
			require.Equal(t, test.expected, params)
		})
	}
}
