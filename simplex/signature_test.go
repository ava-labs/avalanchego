// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/utils/crypto/bls/signer/localsigner"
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
	encodedSig := func(keyType KeyType, b []byte) []byte {
		return (&EncodedSignature{Type: keyType, Bytes: b}).MarshalCanoto()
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
			sig:       encodedSig(KeyTypeMLDSA44, []byte{1}),
		},
		{
			name:      "undefined_signature_type",
			expectErr: errFailedToParseSignature,
			pk:        ownPK,
			sig:       encodedSig(KeyTypeUndefined, []byte{1}),
		},
		{
			name:      "unsupported_key_type",
			expectErr: errUnsupportedKeyType,
			pk:        (&EncodedPublicKey{Type: 99, Bytes: []byte{1}}).MarshalCanoto(),
			sig:       encodedSig(99, []byte{1}),
		},
		{
			name:      "malformed_bls_public_key",
			expectErr: errInvalidPK,
			pk:        (&EncodedPublicKey{Type: KeyTypeBLS, Bytes: []byte{1, 2, 3}}).MarshalCanoto(),
			sig:       validSig,
		},
		{
			name:      "malformed_bls_signature",
			expectErr: errFailedToParseSignature,
			pk:        ownPK,
			sig:       encodedSig(KeyTypeBLS, []byte{1, 2, 3}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := verifier.VerifySignature(msg, tt.sig, tt.pk)
			require.ErrorIs(t, err, tt.expectErr)
		})
	}
}

func TestVerifierMLDSA(t *testing.T) {
	var verifier Verifier
	msg := []byte("msg")

	for _, keyType := range []KeyType{KeyTypeMLDSA44, KeyTypeMLDSA65, KeyTypeMLDSA87} {
		t.Run(fmt.Sprint(keyType), func(t *testing.T) {
			sign, pk := newMLDSAKey(t, keyType)
			sig, err := (&Signer{sign: sign}).Sign(msg)
			require.NoError(t, err)

			require.NoError(t, verifier.VerifySignature(msg, sig, pk))
			require.ErrorIs(t, verifier.VerifySignature([]byte("other msg"), sig, pk), errSignatureVerificationFailed)
			require.ErrorIs(t, verifier.VerifySignature(msg, (&EncodedSignature{Type: keyType}).MarshalCanoto(), pk), errFailedToParseSignature)
			malformedPK := (&EncodedPublicKey{Type: keyType, Bytes: []byte{1, 2, 3}}).MarshalCanoto()
			require.ErrorIs(t, verifier.VerifySignature(msg, sig, malformedPK), errInvalidPK)
		})
	}
}
