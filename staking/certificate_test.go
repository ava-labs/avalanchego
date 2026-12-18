// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package staking

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"testing"

	"github.com/stretchr/testify/require"
)

// KeyType MUST name the RSA key size, ECDSA curve, and ML-DSA parameter set,
// and MUST name the Go type of any other key.
func TestCertificateKeyType(t *testing.T) {
	rsa2048, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	p256, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	mldsa65, err := mldsa.GenerateKey(mldsa.MLDSA65())
	require.NoError(t, err)

	ed25519Pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	tests := []struct {
		name     string
		pub      crypto.PublicKey
		expected string
	}{
		{
			name:     "rsa2048",
			pub:      rsa2048.Public(),
			expected: "RSA-2048",
		},
		{
			name:     "p256",
			pub:      p256.Public(),
			expected: "ECDSA-P-256",
		},
		{
			name:     "mldsa65",
			pub:      mldsa65.PublicKey(),
			expected: "ML-DSA-65",
		},
		{
			name:     "ed25519",
			pub:      ed25519Pub,
			expected: "unknown key type ed25519.PublicKey",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cert := &Certificate{PublicKey: test.pub}
			require.Equal(t, test.expected, cert.KeyType())
		})
	}
}
