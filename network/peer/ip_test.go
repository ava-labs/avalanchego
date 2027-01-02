// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package peer

import (
	"crypto"
	"crypto/mldsa"
	"io"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/staking"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
	"github.com/ava-labs/avalanchego/utils/crypto/bls/signer/localsigner"
)

// contextSigner signs with an ML-DSA key bound to context, ignoring the
// context requested by the caller.
type contextSigner struct {
	*mldsa.PrivateKey
	context string
}

func (s contextSigner) Sign(rand io.Reader, msg []byte, _ crypto.SignerOpts) ([]byte, error) {
	return s.PrivateKey.Sign(rand, msg, &mldsa.Options{Context: s.context})
}

func TestSignedIpVerify(t *testing.T) {
	tlsCert1, err := staking.NewTLSCert()
	require.NoError(t, err)
	cert1, err := staking.ParseCertificate(tlsCert1.Leaf.Raw)
	require.NoError(t, err)
	tlsKey1 := tlsCert1.PrivateKey.(crypto.Signer)
	blsKey1, err := localsigner.New()
	require.NoError(t, err)

	tlsCert2, err := staking.NewTLSCert()
	require.NoError(t, err)
	cert2, err := staking.ParseCertificate(tlsCert2.Leaf.Raw)
	require.NoError(t, err)

	mldsaKey, err := mldsa.GenerateKey(mldsa.MLDSA44())
	require.NoError(t, err)
	mldsaCert := &staking.Certificate{
		PublicKey: mldsaKey.PublicKey(),
	}

	now := time.Now()
	addrPort := netip.AddrPortFrom(
		netip.AddrFrom4([4]byte{1, 2, 3, 4}),
		1,
	)

	type test struct {
		name         string
		tlsSigner    crypto.Signer
		blsSigner    bls.Signer
		expectedCert *staking.Certificate
		ip           UnsignedIP
		maxTimestamp time.Time
		expectedErr  error
	}

	tests := []test{
		{
			name:         "valid (before max time)",
			tlsSigner:    tlsKey1,
			blsSigner:    blsKey1,
			expectedCert: cert1,
			ip: UnsignedIP{
				AddrPort:  addrPort,
				Timestamp: uint64(now.Unix()) - 1,
			},
			maxTimestamp: now,
			expectedErr:  nil,
		},
		{
			name:         "valid (at max time)",
			tlsSigner:    tlsKey1,
			blsSigner:    blsKey1,
			expectedCert: cert1,
			ip: UnsignedIP{
				AddrPort:  addrPort,
				Timestamp: uint64(now.Unix()),
			},
			maxTimestamp: now,
			expectedErr:  nil,
		},
		{
			name:         "timestamp too far ahead",
			tlsSigner:    tlsKey1,
			blsSigner:    blsKey1,
			expectedCert: cert1,
			ip: UnsignedIP{
				AddrPort:  addrPort,
				Timestamp: uint64(now.Unix()) + 1,
			},
			maxTimestamp: now,
			expectedErr:  errTimestampTooFarInFuture,
		},
		{
			name:         "sig from wrong cert",
			tlsSigner:    tlsKey1,
			blsSigner:    blsKey1,
			expectedCert: cert2, // note this isn't cert1
			ip: UnsignedIP{
				Timestamp: uint64(now.Unix()),
			},
			maxTimestamp: now,
			expectedErr:  errInvalidTLSSignature,
		},
		{
			name: "ML-DSA with IP claim context",
			tlsSigner: contextSigner{
				PrivateKey: mldsaKey,
				context:    "avalanche/ip-claim/v1",
			},
			blsSigner:    blsKey1,
			expectedCert: mldsaCert,
			ip: UnsignedIP{
				AddrPort:  addrPort,
				Timestamp: uint64(now.Unix()),
			},
			maxTimestamp: now,
			expectedErr:  nil,
		},
		{
			name: "ML-DSA with block context",
			tlsSigner: contextSigner{
				PrivateKey: mldsaKey,
				context:    "avalanche/block/v1",
			},
			blsSigner:    blsKey1,
			expectedCert: mldsaCert,
			ip: UnsignedIP{
				AddrPort:  addrPort,
				Timestamp: uint64(now.Unix()),
			},
			maxTimestamp: now,
			expectedErr:  errInvalidTLSSignature,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			signedIP, err := tt.ip.Sign(tt.tlsSigner, tt.blsSigner)
			require.NoError(t, err)

			err = signedIP.Verify(tt.expectedCert, tt.maxTimestamp)
			require.ErrorIs(t, err, tt.expectedErr)
		})
	}
}
