// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package chains

import (
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStartupWeight(t *testing.T) {
	tests := []struct {
		bootstrapWeight uint64
		want            uint64
	}{
		{bootstrapWeight: 0, want: 0},
		{bootstrapWeight: 1, want: 1},
		{bootstrapWeight: 2, want: 2},
		{bootstrapWeight: 3, want: 3},
		{bootstrapWeight: 4, want: 3},
		{bootstrapWeight: math.MaxUint64, want: 3 << 62},
	}

	for _, test := range tests {
		t.Run(strconv.FormatUint(test.bootstrapWeight, 10), func(t *testing.T) {
			require.Equal(t, test.want, startupWeight(test.bootstrapWeight))
		})
	}
}
