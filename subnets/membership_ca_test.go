// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package subnets

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/staking/stakingtest"
)

const testLeafValidity = 30 * time.Minute

func verifies(ca *MembershipCA, chain []*x509.Certificate) bool {
	_, err := ca.Certify(chain)
	return err == nil
}

func TestParseMembershipCA(t *testing.T) {
	require := require.New(t)

	root, intermediate := stakingtest.NewPKI(t)
	chain := stakingtest.NodeChain(t, intermediate, "rpc-01", testLeafValidity)
	otherRoot, otherIntermediate := stakingtest.NewPKI(t)
	otherChain := stakingtest.NodeChain(t, otherIntermediate, "rpc-02", testLeafValidity)

	// A staged root rotation trusts both roots.
	ca, err := ParseMembershipCA(slices.Concat(root.CertPEM(), otherRoot.CertPEM()))
	require.NoError(err)
	require.True(verifies(ca, chain))
	require.True(verifies(ca, otherChain))

	// An intermediate can be the trust anchor.
	ca, err = ParseMembershipCA(intermediate.CertPEM())
	require.NoError(err)
	require.True(verifies(ca, chain))

	_, err = ParseMembershipCA([]byte("not PEM at all"))
	require.ErrorIs(err, errNoMembershipCACertificates)

	// A rotation file whose copy was interrupted: the first root parses, so
	// without the check it would load as a CA trusting only the old fleet.
	_, err = ParseMembershipCA(slices.Concat(root.CertPEM(), cutInsideEnd(otherRoot.CertPEM())))
	require.ErrorIs(err, errUndecodedPEM)

	// A root damaged so that it still decodes but no longer parses.
	damaged := pem.EncodeToMemory(&pem.Block{
		Type:  certificatePEMType,
		Bytes: otherRoot.Certificate().Raw[:100],
	})
	_, err = ParseMembershipCA(slices.Concat(root.CertPEM(), damaged))
	require.ErrorIs(err, errMalformedMembershipCA)
}

// cutInsideEnd returns [pemBytes] cut inside its last END line, which leaves
// every BEGIN and END marker in place.
func cutInsideEnd(pemBytes []byte) []byte {
	trimmed := bytes.TrimSpace(pemBytes)
	return trimmed[:len(trimmed)-len("-----")]
}

func TestMembershipCACertify(t *testing.T) {
	require := require.New(t)

	root, intermediate := stakingtest.NewPKI(t)
	chain := stakingtest.NodeChain(t, intermediate, "rpc-01", testLeafValidity)
	ca, err := ParseMembershipCA(root.CertPEM())
	require.NoError(err)

	// Membership ends with the earliest certificate in the chain, here the leaf.
	expiresAt, err := ca.Certify(chain)
	require.NoError(err)
	require.Equal(chain[0].NotAfter, expiresAt)

	// A node that installed its leaf without the intermediate.
	require.False(verifies(ca, chain[:1]))
	// Every stock peer, and every validator.
	require.False(verifies(ca, stakingtest.SelfSignedChain(t)))
	_, otherIntermediate := stakingtest.NewPKI(t)
	require.False(verifies(ca, stakingtest.NodeChain(t, otherIntermediate, "rpc-02", testLeafValidity)))
	// The whole chain's validity is checked, so a valid leaf stops being a
	// member when its issuer expires.
	expiredIntermediate := root.NewIntermediateCA(t, "Expired Nodes CA", -time.Minute)
	require.False(verifies(ca, stakingtest.NodeChain(t, expiredIntermediate, "rpc-04", testLeafValidity)))
	_, err = ca.Certify(nil)
	require.ErrorIs(err, errNoChain)
}

// TestMembershipCAMLDSA checks a post-quantum membership CA: an ML-DSA root and
// issuing CA that sign a node's classical leaf.
func TestMembershipCAMLDSA(t *testing.T) {
	require := require.New(t)

	root := stakingtest.NewRootCAWithKey(t, "Test ML-DSA Root CA", stakingtest.DefaultValidity, newMLDSAKey(t))
	issuing := root.NewIntermediateCAWithKey(t, "Test ML-DSA Nodes CA", stakingtest.DefaultValidity, newMLDSAKey(t))
	ca, err := ParseMembershipCA(root.CertPEM())
	require.NoError(err)

	chain := stakingtest.NodeChain(t, issuing, "rpc-01", testLeafValidity)
	expiresAt, err := ca.Certify(chain)
	require.NoError(err)
	require.Equal(chain[0].NotAfter, expiresAt)
}

func newMLDSAKey(t *testing.T) *mldsa.PrivateKey {
	t.Helper()

	key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	require.NoError(t, err)
	return key
}

// TestMembershipCACertifyAlternativeChains checks the expiry when a leaf
// verifies through more than one chain: an issuing intermediate renewed under
// the same key is a second certificate for the same issuer.
func TestMembershipCACertifyAlternativeChains(t *testing.T) {
	require := require.New(t)

	root := stakingtest.NewRootCA(t, "Test Root CA", 4*time.Hour)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(err)
	original := root.NewIntermediateCAWithKey(t, "Test Nodes CA", time.Hour, key)
	renewed := root.NewIntermediateCAWithKey(t, "Test Nodes CA", 2*time.Hour, key)
	// The leaf outlives both, so each chain ends with its intermediate.
	chain := append(stakingtest.NodeChain(t, original, "rpc-01", 3*time.Hour), renewed.Certificate())

	ca, err := ParseMembershipCA(root.CertPEM())
	require.NoError(err)
	expiresAt, err := ca.Certify(chain)
	require.NoError(err)
	require.Equal(renewed.Certificate().NotAfter, expiresAt)

	// Revoking the renewed intermediate leaves only the original's chain.
	ca, err = ParseMembershipCAWithCRL(root.CertPEM(), crlPEM(t, root, 1, renewed.Certificate()))
	require.NoError(err)
	expiresAt, err = ca.Certify(chain)
	require.NoError(err)
	require.Equal(original.Certificate().NotAfter, expiresAt)
}

// TestMembershipCACertifyBoundsPathBuilding checks the limits on the work a
// peer's chain can cause: keys no staking certificate holds, and chains longer
// than maxMembershipChainLen, are refused before path building.
func TestMembershipCACertifyBoundsPathBuilding(t *testing.T) {
	require := require.New(t)

	root, intermediate := stakingtest.NewPKI(t)
	chain := stakingtest.NodeChain(t, intermediate, "rpc-01", testLeafValidity)
	ca, err := ParseMembershipCA(root.CertPEM())
	require.NoError(err)

	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	require.NoError(err)
	p384Intermediate := root.NewIntermediateCAWithKey(t, "P-384 Nodes CA", stakingtest.DefaultValidity, key)
	_, err = ca.Certify(stakingtest.NodeChain(t, p384Intermediate, "rpc-05", testLeafValidity))
	require.ErrorIs(err, errNotStakingKey)

	// Decoys carrying the real issuer's subject are each a candidate parent to
	// check a signature against.
	decoys := make([]*x509.Certificate, 0, maxMembershipChainLen)
	for range maxMembershipChainLen {
		otherRoot := stakingtest.NewRootCA(t, "Test Root CA", stakingtest.DefaultValidity)
		decoys = append(decoys, otherRoot.NewIntermediateCA(t, "Test Nodes CA", stakingtest.DefaultValidity).Certificate())
	}
	padded := slices.Concat(chain[:1], decoys, chain[1:])
	require.Greater(len(padded), maxMembershipChainLen)
	_, err = ca.Certify(padded)
	require.ErrorIs(err, errChainTooLong)

	// Within the limit, decoys are only wasted work.
	withinLimit := slices.Concat(chain[:1], decoys[:maxMembershipChainLen-2], chain[1:])
	require.Len(withinLimit, maxMembershipChainLen)
	require.True(verifies(ca, withinLimit))
}

func crlPEM(t *testing.T, ca *stakingtest.CA, number int64, revoked ...*x509.Certificate) []byte {
	return ca.CRLPEM(t, number, stakingtest.DefaultValidity, revoked...)
}

// reencoded returns [cert] with its ECDSA signature's s replaced by n-s. The
// result is a different certificate, and so a different node ID, that still
// verifies: anyone holding a leaf's key can mint it without the CA.
func reencoded(t *testing.T, cert *x509.Certificate) *x509.Certificate {
	t.Helper()
	require := require.New(t)

	var signature struct{ R, S *big.Int }
	_, err := asn1.Unmarshal(cert.Signature, &signature)
	require.NoError(err)
	signature.S.Sub(elliptic.P256().Params().N, signature.S)
	flipped, err := asn1.Marshal(signature)
	require.NoError(err)

	var outer struct {
		TBSCertificate     asn1.RawValue
		SignatureAlgorithm asn1.RawValue
		SignatureValue     asn1.BitString
	}
	_, err = asn1.Unmarshal(cert.Raw, &outer)
	require.NoError(err)
	outer.SignatureValue = asn1.BitString{Bytes: flipped, BitLength: 8 * len(flipped)}
	der, err := asn1.Marshal(outer)
	require.NoError(err)

	twin, err := x509.ParseCertificate(der)
	require.NoError(err)
	require.NotEqual(cert.Raw, twin.Raw)
	require.Equal(cert.RawTBSCertificate, twin.RawTBSCertificate)
	return twin
}

func TestParseMembershipCAWithCRL(t *testing.T) {
	require := require.New(t)

	root, intermediate := stakingtest.NewPKI(t)
	revokedChain := stakingtest.NodeChain(t, intermediate, "rpc-01", testLeafValidity)
	keptChain := stakingtest.NodeChain(t, intermediate, "rpc-02", testLeafValidity)
	// The node a revocation targets holds its own key, so it can always present
	// a re-encoded twin under a new node ID. A list must still catch it.
	leafTwin := []*x509.Certificate{reencoded(t, revokedChain[0]), revokedChain[1]}
	intermediateTwin := []*x509.Certificate{keptChain[0], reencoded(t, keptChain[1])}

	// An empty list revokes nothing, so the twins are valid chains.
	ca, err := ParseMembershipCAWithCRL(root.CertPEM(), crlPEM(t, intermediate, 1))
	require.NoError(err)
	require.True(verifies(ca, revokedChain))
	require.True(verifies(ca, leafTwin))
	require.True(verifies(ca, intermediateTwin))

	// A list from the issuing intermediate revokes only what it names, by
	// serial.
	ca, err = ParseMembershipCAWithCRL(root.CertPEM(), crlPEM(t, intermediate, 1, revokedChain[0]))
	require.NoError(err)
	require.Len(ca.CRLs(), 1)
	_, err = ca.Certify(revokedChain)
	require.ErrorIs(err, ErrChainRevoked)
	require.False(verifies(ca, leafTwin))
	require.True(verifies(ca, keptChain))

	// A list from a root revokes an intermediate and everything under it.
	ca, err = ParseMembershipCAWithCRL(root.CertPEM(), crlPEM(t, root, 1, intermediate.Certificate()))
	require.NoError(err)
	require.False(verifies(ca, revokedChain))
	require.False(verifies(ca, intermediateTwin))

	// nextUpdate is not enforced.
	ca, err = ParseMembershipCAWithCRL(root.CertPEM(), intermediate.CRLPEM(t, 1, -time.Minute, revokedChain[0]))
	require.NoError(err)
	require.False(verifies(ca, revokedChain))

	// Two lists under one issuer revoke what either names.
	ca, err = ParseMembershipCAWithCRL(root.CertPEM(), slices.Concat(
		crlPEM(t, intermediate, 1, revokedChain[0]),
		crlPEM(t, intermediate, 2, keptChain[0]),
	))
	require.NoError(err)
	require.False(verifies(ca, revokedChain))
	require.False(verifies(ca, keptChain))
}

// TestParseMembershipCAWithCRLRefuses checks the list files that fail the
// start, because taking them as given would re-admit revoked certificates.
func TestParseMembershipCAWithCRLRefuses(t *testing.T) {
	require := require.New(t)

	root, intermediate := stakingtest.NewPKI(t)
	leaf := stakingtest.NodeChain(t, intermediate, "rpc-01", testLeafValidity)[0]

	// Dropped without the check, the newest list would re-admit everyone on it.
	newest := crlPEM(t, intermediate, 2, leaf)
	_, err := ParseMembershipCAWithCRL(root.CertPEM(), slices.Concat(crlPEM(t, intermediate, 1, leaf), cutInsideEnd(newest)))
	require.ErrorIs(err, errUndecodedPEM)

	_, err = ParseMembershipCAWithCRL(root.CertPEM(), intermediate.CertPEM())
	require.ErrorIs(err, errNoMembershipCRLs)

	garbage := pem.EncodeToMemory(&pem.Block{Type: crlPEMType, Bytes: []byte("not a list")})
	_, err = ParseMembershipCAWithCRL(root.CertPEM(), garbage)
	require.ErrorIs(err, errMalformedMembershipCRL)

	// A partitioned list carries a critical issuing distribution point. Every
	// critical extension is refused alike, so one stands for the rest.
	partial := intermediate.SignCRLPEM(t, &x509.RevocationList{
		Number:          big.NewInt(1),
		ThisUpdate:      time.Now().Add(-time.Minute),
		NextUpdate:      time.Now().Add(time.Hour),
		ExtraExtensions: []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 28}, Critical: true, Value: []byte{0x30, 0x00}}},
	})
	_, err = ParseMembershipCAWithCRL(root.CertPEM(), partial)
	require.ErrorIs(err, errCriticalMembershipCRLExtension)
}

// TestConfigLoadMembershipCA checks that each CA and CRL key reaches the CA,
// and that the digests are of the bytes read.
func TestConfigLoadMembershipCA(t *testing.T) {
	root, intermediate := stakingtest.NewPKI(t)
	chain := stakingtest.NodeChain(t, intermediate, "rpc-01", testLeafValidity)
	rootPEM := []string{string(root.CertPEM())}
	revocations := crlPEM(t, intermediate, 1, chain[0])

	dir := t.TempDir()
	caPath := filepath.Join(dir, "membership-ca.pem")
	require.NoError(t, os.WriteFile(caPath, root.CertPEM(), 0o600))
	crlPath := filepath.Join(dir, "membership-crl.pem")
	require.NoError(t, os.WriteFile(crlPath, revocations, 0o600))

	tests := map[string]struct {
		config      Config
		expectedErr error
		wantCA      bool // a CA is loaded
		certifies   bool // and it certifies chain
		withCRL     bool // and it read revocations
	}{
		"membershipCAPath": {
			config:    Config{MembershipCAPath: caPath},
			wantCA:    true,
			certifies: true,
		},
		"membershipCAContent": {
			config:    Config{MembershipCAContent: rootPEM},
			wantCA:    true,
			certifies: true,
		},
		"membershipCRLPath": {
			config:  Config{MembershipCAContent: rootPEM, MembershipCRLPath: crlPath},
			wantCA:  true,
			withCRL: true,
		},
		"membershipCRLContent": {
			config:  Config{MembershipCAContent: rootPEM, MembershipCRLContent: []string{string(revocations)}},
			wantCA:  true,
			withCRL: true,
		},
		"unset": {},
		"missing file": {
			config:      Config{MembershipCAPath: filepath.Join(dir, "absent.pem")},
			expectedErr: os.ErrNotExist,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			require := require.New(t)

			ca, digests, err := test.config.LoadMembershipCA()
			require.ErrorIs(err, test.expectedErr)
			if !test.wantCA {
				require.Nil(ca)
				return
			}
			require.Equal(test.certifies, verifies(ca, chain))
			require.Equal(sha256.Sum256(root.CertPEM()), digests.CA)
			var wantCRL [sha256.Size]byte
			if test.withCRL {
				wantCRL = sha256.Sum256(revocations)
			}
			require.Equal(wantCRL, digests.CRL)
		})
	}
}
