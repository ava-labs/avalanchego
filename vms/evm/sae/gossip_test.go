// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/p2p"
	"github.com/ava-labs/avalanchego/network/p2p/gossip"
	"github.com/ava-labs/avalanchego/utils"

	snowcommon "github.com/ava-labs/avalanchego/snow/engine/common"
)

func TestPullWithholder(t *testing.T) {
	now := time.Unix(100, 0)
	forwarded := []byte("forwarded")

	tests := []struct {
		name     string
		until    time.Time
		withheld bool
	}{
		{
			name: "not_proposer",
		},
		{
			name:     "inside_window",
			until:    now.Add(time.Millisecond),
			withheld: true,
		},
		{
			name:  "window_end",
			until: now,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			until := new(utils.Atomic[time.Time])
			until.Set(test.until)
			h := pullWithholder{
				Handler: p2p.TestHandler{
					AppRequestF: func(context.Context, ids.NodeID, time.Time, []byte) ([]byte, *snowcommon.AppError) {
						return forwarded, nil
					},
				},
				until: until,
				now:   func() time.Time { return now },
			}

			got, appErr := h.AppRequest(t.Context(), ids.EmptyNodeID, time.Time{}, nil)
			require.Nilf(t, appErr, "%T.AppRequest()", h)
			if !test.withheld {
				require.Equalf(t, forwarded, got, "%T.AppRequest()", h)
				return
			}
			txs, err := gossip.ParseAppResponse(got)
			require.NoErrorf(t, err, "gossip.ParseAppResponse(%T.AppRequest())", h)
			require.Emptyf(t, txs, "gossip.ParseAppResponse(%T.AppRequest())", h)
		})
	}
}
