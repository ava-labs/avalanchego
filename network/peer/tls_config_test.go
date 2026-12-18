// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package peer_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ed25519"

	"github.com/ava-labs/avalanchego/network/peer"
	"github.com/ava-labs/avalanchego/staking"
)

func TestValidateCertificate(t *testing.T) {
	rsa2048, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	rsa3072, err := rsa.GenerateKey(rand.Reader, 3072)
	require.NoError(t, err)
	rsa4096, err := rsa.GenerateKey(rand.Reader, 4096)
	require.NoError(t, err)

	p256, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	require.NoError(t, err)

	ed25519PK, ed25519SK, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	mldsa44, err := mldsa.GenerateKey(mldsa.MLDSA44())
	require.NoError(t, err)
	mldsa65, err := mldsa.GenerateKey(mldsa.MLDSA65())
	require.NoError(t, err)
	mldsa87, err := mldsa.GenerateKey(mldsa.MLDSA87())
	require.NoError(t, err)

	tests := []struct {
		name  string
		state tls.ConnectionState
		want  error
	}{
		{
			name: "rsa2048",
			state: tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{
					makeCert(t, rsa2048, &rsa2048.PublicKey),
				},
			},
		},
		{
			name: "rsa3072",
			state: tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{
					makeCert(t, rsa3072, &rsa3072.PublicKey),
				},
			},
			want: staking.ErrUnsupportedRSAModulusBitLen,
		},
		{
			name: "rsa4096",
			state: tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{
					makeCert(t, rsa4096, &rsa4096.PublicKey),
				},
			},
		},
		{
			name: "p256",
			state: tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{
					makeCert(t, p256, &p256.PublicKey),
				},
			},
		},
		{
			name: "p384",
			state: tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{
					makeCert(t, p384, &p384.PublicKey),
				},
			},
			want: peer.ErrCurveMismatch,
		},
		{
			name: "ed25519",
			state: tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{
					makeCert(t, ed25519SK, ed25519PK),
				},
			},
			want: peer.ErrUnsupportedKeyType,
		},
		{
			name: "mldsa44",
			state: tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{
					makeCert(t, mldsa44, mldsa44.PublicKey()),
				},
			},
		},
		{
			name: "mldsa65",
			state: tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{
					makeCert(t, mldsa65, mldsa65.PublicKey()),
				},
			},
		},
		{
			name: "mldsa87",
			state: tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{
					makeCert(t, mldsa87, mldsa87.PublicKey()),
				},
			},
		},
		{
			name:  "no_certs",
			state: tls.ConnectionState{},
			want:  peer.ErrNoCertsSent,
		},
		{
			name: "nil_cert",
			state: tls.ConnectionState{
				PeerCertificates: []*x509.Certificate{nil},
			},
			want: peer.ErrEmptyCert,
		},
		{
			name: "nil_public_key",
			state: func() tls.ConnectionState {
				cert := makeCert(t, rsa2048, &rsa2048.PublicKey)
				cert.PublicKey = nil
				return tls.ConnectionState{
					PeerCertificates: []*x509.Certificate{cert},
				}
			}(),
			want: peer.ErrUnsupportedKeyType,
		},
		{
			name: "typed_nil_public_key_rsa",
			state: func() tls.ConnectionState {
				cert := makeCert(t, rsa2048, &rsa2048.PublicKey)
				cert.PublicKey = (*rsa.PublicKey)(nil)
				return tls.ConnectionState{
					PeerCertificates: []*x509.Certificate{cert},
				}
			}(),
			want: staking.ErrInvalidRSAPublicKey,
		},
		{
			name: "typed_nil_public_key_ecdsa",
			state: func() tls.ConnectionState {
				cert := makeCert(t, p256, &p256.PublicKey)
				cert.PublicKey = (*ecdsa.PublicKey)(nil)
				return tls.ConnectionState{
					PeerCertificates: []*x509.Certificate{cert},
				}
			}(),
			want: peer.ErrEmptyPublicKey,
		},
		{
			name: "typed_nil_public_key_mldsa",
			state: func() tls.ConnectionState {
				cert := makeCert(t, mldsa44, mldsa44.PublicKey())
				cert.PublicKey = (*mldsa.PublicKey)(nil)
				return tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}
			}(),
			want: peer.ErrEmptyPublicKey,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := peer.ValidateCertificate(test.state)
			require.ErrorIs(t, err, test.want)
		})
	}
}
