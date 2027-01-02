// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package staking

import (
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	_ "embed"
)

//go:embed large_rsa_key.cert
var largeRSAKeyCert []byte

// newMLDSACertificate returns a DER encoded staking certificate self-signed by
// sk.
func newMLDSACertificate(t *testing.T, sk *mldsa.PrivateKey) []byte {
	t.Helper()

	template := &x509.Certificate{
		SerialNumber:          big.NewInt(0),
		NotBefore:             time.Date(2000, time.January, 0, 0, 0, 0, 0, time.UTC),
		NotAfter:              time.Now().AddDate(100, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	certBytes, err := x509.CreateCertificate(rand.Reader, template, template, sk.PublicKey(), sk)
	require.NoError(t, err)
	return certBytes
}

func TestParseCheckLargeCert(t *testing.T) {
	_, err := ParseCertificate(largeRSAKeyCert)
	require.ErrorIs(t, err, ErrUnsupportedRSAModulusBitLen)
}

func TestParseCertificateTooLarge(t *testing.T) {
	_, err := ParseCertificate(make([]byte, MaxCertificateLen+1))
	require.ErrorIs(t, err, ErrCertificateTooLarge)
}

func TestParseCertificateMLDSA(t *testing.T) {
	for _, params := range mldsaParameters {
		t.Run(params.String(), func(t *testing.T) {
			sk, err := mldsa.GenerateKey(params)
			require.NoError(t, err)

			certBytes := newMLDSACertificate(t, sk)
			cert, err := ParseCertificate(certBytes)
			require.NoError(t, err)
			require.Equal(t, certBytes, cert.Raw)
			require.True(t, sk.PublicKey().Equal(cert.PublicKey))
		})
	}
}

// The public key encoding MUST match the parameters named by the OID.
func TestParsePublicKeyMLDSAParametersMismatch(t *testing.T) {
	sk, err := mldsa.GenerateKey(mldsa.MLDSA65())
	require.NoError(t, err)

	pkBytes := sk.PublicKey().Bytes()
	_, err = parsePublicKey(
		oidPublicKeyMLDSA44,
		asn1.BitString{
			Bytes:     pkBytes,
			BitLength: 8 * len(pkBytes),
		},
	)
	require.ErrorIs(t, err, ErrInvalidMLDSAPublicKey)
}

func BenchmarkParse(b *testing.B) {
	tlsCert, err := NewTLSCert()
	require.NoError(b, err)

	bytes := tlsCert.Leaf.Raw

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err = ParseCertificate(bytes)
		require.NoError(b, err)
	}
}

func TestValidateRSAPublicKeyIsWellFormed(t *testing.T) {
	validKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	for _, testCase := range []struct {
		description string
		expectErr   error
		getPK       func() rsa.PublicKey
	}{
		{
			description: "valid public key",
			getPK: func() rsa.PublicKey {
				return validKey.PublicKey
			},
		},
		{
			description: "even modulus",
			expectErr:   ErrRSAModulusIsEven,
			getPK: func() rsa.PublicKey {
				evenN := new(big.Int).Set(validKey.N)
				evenN.Add(evenN, big.NewInt(1))
				return rsa.PublicKey{
					N: evenN,
					E: 65537,
				}
			},
		},
		{
			description: "unsupported exponent",
			expectErr:   ErrUnsupportedRSAPublicExponent,
			getPK: func() rsa.PublicKey {
				return rsa.PublicKey{
					N: validKey.N,
					E: 3,
				}
			},
		},
		{
			description: "unsupported modulus bit len",
			expectErr:   ErrUnsupportedRSAModulusBitLen,
			getPK: func() rsa.PublicKey {
				bigMod := new(big.Int).Set(validKey.N)
				bigMod.Lsh(bigMod, 2049)
				return rsa.PublicKey{
					N: bigMod,
					E: 65537,
				}
			},
		},
		{
			description: "not positive modulus",
			expectErr:   ErrRSAModulusNotPositive,
			getPK: func() rsa.PublicKey {
				minusN := new(big.Int).Set(validKey.N)
				minusN.Neg(minusN)
				return rsa.PublicKey{
					N: minusN,
					E: 65537,
				}
			},
		},
	} {
		t.Run(testCase.description, func(t *testing.T) {
			pk := testCase.getPK()
			err := ValidateRSAPublicKeyIsWellFormed(&pk)
			require.ErrorIs(t, err, testCase.expectErr)
		})
	}
}
