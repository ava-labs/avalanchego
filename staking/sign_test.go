// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package staking

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// wrappedSigner hides the concrete type of the embedded signer.
type wrappedSigner struct {
	crypto.Signer
}

// Signatures produced by Sign MUST pass CheckSignature for every supported key
// type, including when the signer is wrapped.
func TestSign(t *testing.T) {
	rsa2048, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	p256, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	mldsa44, err := mldsa.GenerateKey(mldsa.MLDSA44())
	require.NoError(t, err)

	tests := []struct {
		name   string
		signer crypto.Signer
	}{
		{
			name:   "rsa2048",
			signer: rsa2048,
		},
		{
			name:   "p256",
			signer: p256,
		},
		{
			name:   "mldsa44",
			signer: mldsa44,
		},
		{
			name:   "wrapped_mldsa44",
			signer: wrappedSigner{Signer: mldsa44},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			template := &x509.Certificate{
				SerialNumber:          big.NewInt(0),
				NotBefore:             time.Date(2000, time.January, 0, 0, 0, 0, 0, time.UTC),
				NotAfter:              time.Now().AddDate(100, 0, 0),
				KeyUsage:              x509.KeyUsageDigitalSignature,
				BasicConstraintsValid: true,
			}
			certBytes, err := x509.CreateCertificate(rand.Reader, template, template, test.signer.Public(), test.signer)
			require.NoError(t, err)

			cert, err := ParseCertificate(certBytes)
			require.NoError(t, err)

			msg := []byte("msg")
			signature, err := Sign(test.signer, msg, IPClaimContext)
			require.NoError(t, err)
			require.NoError(t, CheckSignature(cert, msg, signature, IPClaimContext))
		})
	}
}
