// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package staking

import (
	"crypto"
	"crypto/mldsa"
	"crypto/rand"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/utils/hashing"
)

func TestCheckSignatureMLDSA(t *testing.T) {
	msg := []byte("msg")
	for _, params := range mldsaParameters {
		t.Run(params.String(), func(t *testing.T) {
			sk, err := mldsa.GenerateKey(params)
			require.NoError(t, err)

			cert, err := ParseCertificate(newMLDSACertificate(t, sk))
			require.NoError(t, err)

			signature, err := sk.Sign(rand.Reader, msg, &mldsa.Options{Context: IPClaimContext})
			require.NoError(t, err)
			require.NoError(t, CheckSignature(cert, msg, signature, IPClaimContext))

			// The signature is bound to its context.
			err = CheckSignature(cert, msg, signature, BlockContext)
			require.ErrorIs(t, err, ErrMLDSAVerificationFailure)

			// Unlike RSA and ECDSA, ML-DSA signs msg without pre-hashing.
			hashSignature, err := sk.Sign(rand.Reader, hashing.ComputeHash256(msg), &mldsa.Options{Context: IPClaimContext})
			require.NoError(t, err)
			err = CheckSignature(cert, msg, hashSignature, IPClaimContext)
			require.ErrorIs(t, err, ErrMLDSAVerificationFailure)
		})
	}
}

func BenchmarkSign(b *testing.B) {
	tlsCert, err := NewTLSCert()
	require.NoError(b, err)

	signer := tlsCert.PrivateKey.(crypto.Signer)
	msg := []byte("msg")
	hash := hashing.ComputeHash256(msg)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := signer.Sign(rand.Reader, hash, crypto.SHA256)
		require.NoError(b, err)
	}
}

func BenchmarkVerify(b *testing.B) {
	tlsCert, err := NewTLSCert()
	require.NoError(b, err)

	signer := tlsCert.PrivateKey.(crypto.Signer)
	msg := []byte("msg")
	signature, err := signer.Sign(
		rand.Reader,
		hashing.ComputeHash256(msg),
		crypto.SHA256,
	)
	require.NoError(b, err)

	certBytes := tlsCert.Leaf.Raw
	cert, err := ParseCertificate(certBytes)
	require.NoError(b, err)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		err := CheckSignature(cert, msg, signature, IPClaimContext)
		require.NoError(b, err)
	}
}
