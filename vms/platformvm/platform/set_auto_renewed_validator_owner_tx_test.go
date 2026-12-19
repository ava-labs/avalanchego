// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package platform

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/snowtest"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/vms/components/avax"
	"github.com/ava-labs/avalanchego/vms/secp256k1fx"
)

func validOwnerRotationTx(ctx *snowtestContext) *SetAutoRenewedValidatorOwnerTx {
	return &SetAutoRenewedValidatorOwnerTx{
		BaseTx: BaseTx{BaseTx: avax.BaseTx{
			NetworkID:    ctx.NetworkID,
			BlockchainID: ctx.ChainID,
		}},
		TxID:  ids.GenerateTestID(),
		Role:  StakeOwnerRole,
		Auth:  &secp256k1fx.Input{SigIndices: []uint32{0}},
		Owner: &secp256k1fx.OutputOwners{Threshold: 1, Addrs: []ids.ShortID{ids.GenerateTestShortID()}},
	}
}

type snowtestContext = struct {
	NetworkID uint32
	ChainID   ids.ID
}

func TestSetAutoRenewedValidatorOwnerTxSyntacticVerify(t *testing.T) {
	ctx := snowtest.Context(t, constants.PlatformChainID)
	c := &snowtestContext{NetworkID: ctx.NetworkID, ChainID: ctx.ChainID}

	tests := []struct {
		name    string
		mutate  func(*SetAutoRenewedValidatorOwnerTx) *SetAutoRenewedValidatorOwnerTx
		wantErr error
	}{
		{
			name:   "valid",
			mutate: func(tx *SetAutoRenewedValidatorOwnerTx) *SetAutoRenewedValidatorOwnerTx { return tx },
		},
		{
			name:    "nil tx",
			mutate:  func(*SetAutoRenewedValidatorOwnerTx) *SetAutoRenewedValidatorOwnerTx { return nil },
			wantErr: ErrNilTx,
		},
		{
			name: "missing tx id",
			mutate: func(tx *SetAutoRenewedValidatorOwnerTx) *SetAutoRenewedValidatorOwnerTx {
				tx.TxID = ids.Empty
				return tx
			},
			wantErr: errMissingTxID,
		},
		{
			name: "invalid role",
			mutate: func(tx *SetAutoRenewedValidatorOwnerTx) *SetAutoRenewedValidatorOwnerTx {
				tx.Role = NumOwnerRoles
				return tx
			},
			wantErr: ErrInvalidOwnerRole,
		},
		{
			name: "missing owner",
			mutate: func(tx *SetAutoRenewedValidatorOwnerTx) *SetAutoRenewedValidatorOwnerTx {
				tx.Owner = nil
				return tx
			},
			wantErr: errMissingOwner,
		},
		{
			name: "invalid owner",
			mutate: func(tx *SetAutoRenewedValidatorOwnerTx) *SetAutoRenewedValidatorOwnerTx {
				tx.Owner = &secp256k1fx.OutputOwners{Threshold: 2, Addrs: []ids.ShortID{ids.GenerateTestShortID()}}
				return tx
			},
			wantErr: secp256k1fx.ErrOutputUnspendable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx := tt.mutate(validOwnerRotationTx(c))
			err := tx.SyntacticVerify(ctx)
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestSetAutoRenewedValidatorOwnerTxSerialization(t *testing.T) {
	require := require.New(t)
	ctx := snowtest.Context(t, constants.PlatformChainID)

	var utx UnsignedTx = validOwnerRotationTx(&snowtestContext{NetworkID: ctx.NetworkID, ChainID: ctx.ChainID})
	b, err := Codec.Marshal(CodecVersion, &utx)
	require.NoError(err)

	typeID := binary.BigEndian.Uint32(b[2:6])
	t.Logf("SetAutoRenewedValidatorOwnerTx type ID: %d (0x%x)", typeID, typeID)

	var parsed UnsignedTx
	_, err = Codec.Unmarshal(b, &parsed)
	require.NoError(err)
	require.IsType(&SetAutoRenewedValidatorOwnerTx{}, parsed)

	reencoded, err := Codec.Marshal(CodecVersion, &parsed)
	require.NoError(err)
	require.Equal(b, reencoded)
}
