// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package cchain

import (
	"time"

	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/vms"
	"github.com/ava-labs/avalanchego/vms/evm/adaptor"
)

var _ vms.Factory = (*Factory)(nil)

// Factory creates new C-Chain VMs.
type Factory struct{}

// New creates a new C-Chain VM.
func (*Factory) New(log logging.Logger) (interface{}, error) {
	log.Info("Creating new C-Chain VM")
	vm := &VM{
		pullGossipPeriod: time.Second,
		pushGossipPeriod: 100 * time.Millisecond,
		now:              time.Now,
	}
	return adaptor.ConvertWithStateSync(vm), nil
}
