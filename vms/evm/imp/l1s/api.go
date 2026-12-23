// SPDX-License-Identifier: BUSL-1.1
// Copyright (C) 2026, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package l1s

import (
	"github.com/ava-labs/libevm/common/hexutil"

	"github.com/ava-labs/avalanchego/graft/evm/uptimetracker"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/vms/evm/imp/l1s/l1sclient"
	"github.com/ava-labs/avalanchego/vms/evm/sae/rpc"
)

const (
	// apiValidator enables [validatorService] through the "apis" config.
	apiValidator rpc.API = "validator"
	// validatorNamespace is the JSON-RPC namespace of [validatorService].
	validatorNamespace = "validator"
)

// validatorService is the JSON-RPC service for validator data that only this
// node observes.
//
// The type is unexported but its methods are exported because the RPC server
// reflects on them to dispatch requests.
type validatorService struct {
	uptime *uptimetracker.UptimeTracker
}

// Uptime returns the uptime of `validationID`.
func (s *validatorService) Uptime(validationID ids.ID) (*l1sclient.Uptime, error) {
	upDuration, lastUpdated, err := s.uptime.GetUptime(validationID)
	if err != nil {
		return nil, err
	}
	return &l1sclient.Uptime{
		Seconds:     hexutil.Uint64(upDuration.Seconds()),
		LastUpdated: hexutil.Uint64(lastUpdated.Unix()), // #nosec G115 -- lastUpdated is a clock reading, which is after the Unix epoch
	}, nil
}
