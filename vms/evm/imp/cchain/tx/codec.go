// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package tx

import (
	"errors"
	"math"

	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/params"

	"github.com/ava-labs/avalanchego/codec"
	"github.com/ava-labs/avalanchego/codec/linearcodec"
	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/utils/wrappers"
	"github.com/ava-labs/avalanchego/vms/components/avax"
	"github.com/ava-labs/avalanchego/vms/evm/imp/cchain/cparams"
	"github.com/ava-labs/avalanchego/vms/evm/imp/cchain/libevm/customtypes"
	"github.com/ava-labs/avalanchego/vms/secp256k1fx"
)

const codecVersion uint16 = 0

var c codec.Manager

func init() {
	// The codec marshals both individual transactions and transaction slices,
	// so size is enforced by the p2p layer, mempool, and block builder rather
	// than by the codec itself.
	c = codec.NewManager(math.MaxInt)

	// Registration order impacts the typeID included in the canonical format.
	// We skip registrations in specific locations so that UTXOs in shared
	// memory share the same serialized format as on the P-Chain and X-Chain.
	var (
		lc   = linearcodec.NewDefault()
		errs = wrappers.Errs{}
	)
	errs.Add(
		lc.RegisterType(&Import{}),
		lc.RegisterType(&Export{}),
	)
	lc.SkipRegistrations(3)
	errs.Add(
		lc.RegisterType(&secp256k1fx.TransferInput{}),
	)
	lc.SkipRegistrations(1)
	errs.Add(
		lc.RegisterType(&secp256k1fx.TransferOutput{}),
	)
	lc.SkipRegistrations(1)
	errs.Add(
		lc.RegisterType(&secp256k1fx.Credential{}),
		c.RegisterCodec(codecVersion, lc),
	)
	if errs.Errored() {
		panic(errs.Err)
	}
}

// MarshalSlice returns the canonical binary format of a slice of transactions.
func MarshalSlice(txs []*Tx) ([]byte, error) {
	if len(txs) == 0 {
		return nil, nil
	}
	return c.Marshal(codecVersion, txs)
}

var errInefficientSlicePacking = errors.New("inefficient slice packing: empty slices should be packed as nil")

// ParseSlice deserializes a slice of [Tx] from its canonical binary format.
func ParseSlice(b []byte) ([]*Tx, error) {
	if len(b) == 0 {
		return nil, nil
	}

	var txs []*Tx
	if _, err := c.Unmarshal(b, &txs); err != nil {
		return nil, err
	}
	if len(txs) == 0 {
		return nil, errInefficientSlicePacking
	}
	return txs, nil
}

// FromBlock parses the transactions in b's extData, using the encoding that
// config specifies at b's timestamp.
func FromBlock(config *params.ChainConfig, b *types.Block) ([]*Tx, error) {
	extData := customtypes.BlockExtData(b)
	if cparams.GetExtra(config).IsActive(upgrade.ApricotPhase5, b.Time()) {
		return ParseSlice(extData)
	}
	if len(extData) == 0 {
		return nil, nil
	}
	t, err := Parse(extData)
	if err != nil {
		return nil, err
	}
	return []*Tx{t}, nil
}

// MarshalUTXO serializes an [avax.UTXO] to its canonical binary format.
func MarshalUTXO(utxo *avax.UTXO) ([]byte, error) {
	return c.Marshal(codecVersion, utxo)
}

// ParseUTXO deserializes an [avax.UTXO] from its canonical binary format.
func ParseUTXO(b []byte) (*avax.UTXO, error) {
	utxo := new(avax.UTXO)
	if _, err := c.Unmarshal(b, utxo); err != nil {
		return nil, err
	}
	return utxo, nil
}
