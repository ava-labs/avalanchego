// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package rpc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/utils/set"
)

func TestConfigVerifyAPIs(t *testing.T) {
	const extension API = "extension"

	tests := []struct {
		name    string
		config  Config
		wantErr error
	}{
		{
			name:   "built_in",
			config: Config{APIs: set.Of(APIWeb3)},
		},
		{
			name:    "unknown",
			config:  Config{APIs: set.Of[API]("eth")},
			wantErr: ErrUnknownAPI,
		},
		{
			name: "extension",
			config: Config{
				APIs:       set.Of(extension),
				Extensions: []Extension{{API: extension}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIsf(t, tt.config.Verify(), tt.wantErr, "%T.Verify()", tt.config)
		})
	}
}
