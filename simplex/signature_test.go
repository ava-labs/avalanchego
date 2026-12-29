// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/codec"
	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/utils/crypto/bls/signer/localsigner"
	"github.com/ava-labs/avalanchego/vms/platformvm/warp"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
)

func TestVerifier(t *testing.T) {
	config := newEngineConfig(t, 1)
	signer, verifier, err := NewAuth(config)
	require.NoError(t, err)
	otherKey, err := localsigner.New()
	require.NoError(t, err)
	ownPK := config.Params.InitialValidators[0].PublicKey

	msg := []byte("That's one small step for a man, a giant leap for mankind")
	validSig, err := signer.Sign(msg)
	require.NoError(t, err)
	encodedSig := func(keyType metadata.KeyType, b []byte) []byte {
		return (&metadata.EncodedSignature{Type: keyType, Bytes: b}).MarshalCanoto()
	}

	tests := []struct {
		name      string
		expectErr error
		pk        []byte
		sig       []byte
	}{
		{
			name:      "valid_signature",
			expectErr: nil,
			pk:        ownPK,
			sig:       validSig,
		},
		{
			name:      "wrong_public_key",
			expectErr: errSignatureVerificationFailed,
			pk:        encodePublicKey(otherKey),
			sig:       validSig,
		},
		{
			name:      "invalid_message_encoding",
			expectErr: errSignatureVerificationFailed,
			pk:        ownPK,
			sig: func() []byte {
				// Sign the raw message, without encoding it with the chain ID and network ID.
				sig, keyType, err := config.Sign(msg)
				require.NoError(t, err)
				return encodedSig(keyType, sig)
			}(),
		},
		{
			name:      "invalid_public_key",
			expectErr: errInvalidPK,
			pk:        []byte{0x01, 0x02, 0x03, 0x04, 0x05}, // Incorrect length public key
			sig:       validSig,
		},
		{
			name:      "nil_signature",
			expectErr: errFailedToParseSignature,
			pk:        ownPK,
			sig:       nil,
		},
		{
			name:      "malformed_signature",
			expectErr: errFailedToParseSignature,
			pk:        ownPK,
			sig:       []byte{0x01, 0x02, 0x03}, // Malformed signature
		},
		{
			name:      "trailing_bytes",
			expectErr: errFailedToParseSignature,
			pk:        ownPK,
			sig:       append(slices.Clone(validSig), 0),
		},
		{
			name:      "signature_type_mismatch",
			expectErr: errInvalidSignature,
			pk:        ownPK,
			sig:       encodedSig(99, []byte{1}),
		},
		{
			name:      "undefined_signature_type",
			expectErr: errFailedToParseSignature,
			pk:        ownPK,
			sig:       encodedSig(metadata.KeyTypeUndefined, []byte{1}),
		},
		{
			name:      "unsupported_key_type",
			expectErr: errUnsupportedKeyType,
			pk:        (&metadata.EncodedPublicKey{Type: 99, Bytes: []byte{1}}).MarshalCanoto(),
			sig:       encodedSig(99, []byte{1}),
		},
		{
			name:      "malformed_bls_public_key",
			expectErr: errInvalidPK,
			pk:        (&metadata.EncodedPublicKey{Type: metadata.KeyTypeBLS, Bytes: []byte{1, 2, 3}}).MarshalCanoto(),
			sig:       validSig,
		},
		{
			name:      "malformed_bls_signature",
			expectErr: errFailedToParseSignature,
			pk:        ownPK,
			sig:       encodedSig(metadata.KeyTypeBLS, []byte{1, 2, 3}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := verifier.VerifySignature(msg, tt.sig, tt.pk)
			require.ErrorIs(t, err, tt.expectErr)
		})
	}
}

// TestSignedPayloadIsNotWarpMessage tests that the payload Simplex validators sign cannot be mistaken for a Warp message,
// as both are signed with the same BLS key.
func TestSignedPayloadIsNotWarpMessage(t *testing.T) {
	// Canoto omits fields with zero values, so go over all combinations of zero and non-zero values.
	for _, networkID := range []uint32{0, constants.UnitTestID} {
		for _, chainID := range []ids.ID{ids.Empty, ids.GenerateTestID()} {
			for _, msg := range [][]byte{nil, []byte("message")} {
				t.Run(fmt.Sprintf("network=%d chain=%s message=%q", networkID, chainID, msg), func(t *testing.T) {
					warpMessage, err := warp.NewUnsignedMessage(networkID, chainID, msg)
					require.NoError(t, err)
					payload := encodeMessageToSign(msg, chainID, networkID)
					require.False(t, bytes.HasPrefix(payload, warpMessage.Bytes()[:codec.VersionSize]))
				})
			}
		}
	}
}

// TestSignaturesBoundToChainAndNetwork tests that signatures and quorum certificates created for one chain
// cannot be replayed on another chain or network that has the same validators.
func TestSignaturesBoundToChainAndNetwork(t *testing.T) {
	configs := newNetworkConfigs(t, 4)
	validators := testValidators(configs[0])
	msg := []byte("Those who cannot remember the past are condemned to repeat it")

	signatures := make([]common.Signature, 0, len(configs))
	for _, config := range configs {
		signer, _, err := NewAuth(config)
		require.NoError(t, err)
		sig, err := signer.Sign(msg)
		require.NoError(t, err)
		signatures = append(signatures, common.Signature{
			Signer: common.NodeIDFromAvalancheID(config.Ctx.NodeID),
			Value:  sig,
		})
	}

	qc, err := newTestSignatureAggregator(configs[0]).Aggregate(signatures, validators)
	require.NoError(t, err)

	tests := []struct {
		name      string
		chainID   ids.ID
		networkID uint32
		expectErr error
	}{
		{
			name:      "same_chain_and_network",
			chainID:   configs[0].Ctx.ChainID,
			networkID: configs[0].Ctx.NetworkID,
		},
		{
			name:      "different_chain",
			chainID:   ids.GenerateTestID(),
			networkID: configs[0].Ctx.NetworkID,
			expectErr: errSignatureVerificationFailed,
		},
		{
			name:      "different_network",
			chainID:   configs[0].Ctx.ChainID,
			networkID: configs[0].Ctx.NetworkID + 1,
			expectErr: errSignatureVerificationFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := *configs[0]
			config.Ctx.ChainID = tt.chainID
			config.Ctx.NetworkID = tt.networkID

			_, verifier, err := NewAuth(&config)
			require.NoError(t, err)
			err = verifier.VerifySignature(msg, signatures[0].Value, configs[0].Params.InitialValidators[0].PublicKey)
			require.ErrorIs(t, err, tt.expectErr)

			// The QC as received by a node of the target chain.
			receivedQC, err := newTestQCDeserializer(&config).DeserializeQuorumCertificate(qc.Bytes())
			require.NoError(t, err)
			require.ErrorIs(t, receivedQC.Verify(msg, validators), tt.expectErr)

			// The QC as aggregated by a node of the target chain, out of the replayed signatures.
			aggregatedQC, err := newTestSignatureAggregator(&config).Aggregate(signatures, validators)
			require.NoError(t, err)
			require.ErrorIs(t, aggregatedQC.Verify(msg, validators), tt.expectErr)
		})
	}
}
