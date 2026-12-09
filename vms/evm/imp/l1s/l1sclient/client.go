// SPDX-License-Identifier: BUSL-1.1
// Copyright (C) 2026, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package l1sclient is the typed Go client for `vms/evm/imp/l1s`.
package l1sclient

import (
	"context"

	"github.com/ava-labs/libevm/common/hexutil"
	"github.com/ava-labs/libevm/rpc"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/vms/evm/evmclient"
)

// Uptime is a validation's locally observed uptime.
type Uptime struct {
	// Seconds is the validator's uptime, in seconds.
	Seconds hexutil.Uint64 `json:"seconds"`
	// LastUpdated is the Unix timestamp, in seconds, at which Seconds was
	// computed.
	LastUpdated hexutil.Uint64 `json:"lastUpdated"`
}

// Client talks to a `vms/evm/imp/l1s` chain. It extends [evmclient.Client]
// with the L1-specific JSON-RPC methods.
//
// Construct with [Dial] or [New]. Call [Client.Close] when done.
type Client struct {
	*evmclient.Client
}

// Dial connects a client to the given URL with context.
func Dial(ctx context.Context, rawurl string) (*Client, error) {
	c, err := rpc.DialContext(ctx, rawurl)
	if err != nil {
		return nil, err
	}
	return New(c), nil
}

// New creates a [Client] that uses the given RPC client.
func New(c *rpc.Client) *Client {
	return &Client{evmclient.New(c)}
}

// Uptime returns the uptime of `validationID` as observed by the node.
func (c *Client) Uptime(ctx context.Context, validationID ids.ID) (*Uptime, error) {
	res := &Uptime{}
	if err := c.CallContext(ctx, res, "validator_uptime", validationID); err != nil {
		return nil, err
	}
	return res, nil
}
