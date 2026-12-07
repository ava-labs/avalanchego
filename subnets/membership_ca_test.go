// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package subnets

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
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
	root, intermediate := stakingtest.NewPKI(t)
	chain := stakingtest.NodeChain(t, intermediate, "rpc-01", testLeafValidity)
	otherRoot, otherIntermediate := stakingtest.NewPKI(t)
	otherChain := stakingtest.NodeChain(t, otherIntermediate, "rpc-02", testLeafValidity)

	tests := []struct {
		name  string
		caPEM []byte
		// members are chains the loaded CA must certify.
		members [][]*x509.Certificate
		wantErr error
	}{
		{
			name:    "staged root rotation trusts both roots",
			caPEM:   slices.Concat(root.CertPEM(), otherRoot.CertPEM()),
			members: [][]*x509.Certificate{chain, otherChain},
		},
		{
			name:    "intermediate as the trust anchor",
			caPEM:   intermediate.CertPEM(),
			members: [][]*x509.Certificate{chain},
		},
		{
			name:    "block of another type is skipped, not taken for a root",
			caPEM:   slices.Concat(crlPEM(t, root, 1), root.CertPEM()),
			members: [][]*x509.Certificate{chain},
		},
		{
			name:    "not PEM",
			caPEM:   []byte("not PEM at all"),
			wantErr: errNoMembershipCACertificates,
		},
		{
			// The first root parses, so without the check it would load as a CA
			// trusting only the old fleet.
			name:    "rotation file whose copy was interrupted",
			caPEM:   slices.Concat(root.CertPEM(), cutInsideEnd(otherRoot.CertPEM())),
			wantErr: errUndecodedPEM,
		},
		{
			name: "root that still decodes but no longer parses",
			caPEM: slices.Concat(root.CertPEM(), pem.EncodeToMemory(&pem.Block{
				Type:  certificatePEMType,
				Bytes: otherRoot.Certificate().Raw[:100],
			})),
			wantErr: errMalformedMembershipCA,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require := require.New(t)

			ca, err := ParseMembershipCA(tt.caPEM)
			require.ErrorIs(err, tt.wantErr)
			for _, chain := range tt.members {
				require.True(verifies(ca, chain))
			}
		})
	}
}

// cutInsideEnd returns [pemBytes] cut inside its last END line, which leaves
// every BEGIN and END marker in place.
func cutInsideEnd(pemBytes []byte) []byte {
	trimmed := bytes.TrimSpace(pemBytes)
	return trimmed[:len(trimmed)-len("-----")]
}

func TestMembershipCACertify(t *testing.T) {
	root, intermediate := stakingtest.NewPKI(t)
	chain := stakingtest.NodeChain(t, intermediate, "rpc-01", testLeafValidity)
	ca, err := ParseMembershipCA(root.CertPEM())
	require.NoError(t, err)

	shortRoot := stakingtest.NewRootCA(t, "Short-Lived Root CA", 20*time.Minute)
	shortCA, err := ParseMembershipCA(shortRoot.CertPEM())
	require.NoError(t, err)
	shortIntermediate := shortRoot.NewIntermediateCA(t, "Test Nodes CA", time.Hour)
	_, otherIntermediate := stakingtest.NewPKI(t)
	expiredIntermediate := root.NewIntermediateCA(t, "Expired Nodes CA", -time.Minute)
	issuingCA := intermediate.NewIntermediateCA(t, "Issuing CA", stakingtest.DefaultValidity)
	deepChain := stakingtest.NodeChain(t, issuingCA, "rpc-05", testLeafValidity)

	tests := []struct {
		name  string
		ca    *MembershipCA
		chain []*x509.Certificate
		// wantExpiry is when membership ends, and zero if the chain is refused.
		wantExpiry time.Time
	}{
		{
			name:       "membership ends with the leaf that expires first",
			ca:         ca,
			chain:      chain,
			wantExpiry: chain[0].NotAfter,
		},
		{
			name:       "membership ends with the root that expires first",
			ca:         shortCA,
			chain:      stakingtest.NodeChain(t, shortIntermediate, "rpc-03", testLeafValidity),
			wantExpiry: shortRoot.Certificate().NotAfter,
		},
		{
			name:       "issuing CA precedes its parent",
			ca:         ca,
			chain:      append(deepChain, intermediate.Certificate()),
			wantExpiry: deepChain[0].NotAfter,
		},
		{
			name:       "issuing CA follows its parent",
			ca:         ca,
			chain:      []*x509.Certificate{deepChain[0], intermediate.Certificate(), issuingCA.Certificate()},
			wantExpiry: deepChain[0].NotAfter,
		},
		{
			name:  "leaf installed without its intermediate",
			ca:    ca,
			chain: chain[:1],
		},
		{
			// Every stock peer, and every validator.
			name:  "self-signed leaf",
			ca:    ca,
			chain: stakingtest.SelfSignedChain(t),
		},
		{
			name:  "chain to another root",
			ca:    ca,
			chain: stakingtest.NodeChain(t, otherIntermediate, "rpc-02", testLeafValidity),
		},
		{
			// The whole chain's validity is checked, so a valid leaf stops being
			// a member when its issuer expires.
			name:  "expired intermediate",
			ca:    ca,
			chain: stakingtest.NodeChain(t, expiredIntermediate, "rpc-04", testLeafValidity),
		},
		{
			name: "no chain",
			ca:   ca,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require := require.New(t)

			expiresAt, err := tt.ca.Certify(tt.chain)
			require.Equal(tt.wantExpiry.IsZero(), err != nil, err)
			require.Equal(tt.wantExpiry, expiresAt)
		})
	}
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
// peer's chain can cause: CA keys outside the allowed set, and chains longer
// than maxMembershipChainLen, are refused before path building.
func TestMembershipCACertifyBoundsPathBuilding(t *testing.T) {
	root, intermediate := stakingtest.NewPKI(t)
	chain := stakingtest.NodeChain(t, intermediate, "rpc-01", testLeafValidity)
	ca, err := ParseMembershipCA(root.CertPEM())
	require.NoError(t, err)

	chainWithCAKey := func(key crypto.Signer, err error) []*x509.Certificate {
		require.NoError(t, err)
		issuer := root.NewIntermediateCAWithKey(t, "Test Nodes CA", stakingtest.DefaultValidity, key)
		return stakingtest.NodeChain(t, issuer, "rpc-05", testLeafValidity)
	}

	// The decoys name the same issuer and subject as the real intermediate.
	// Only the signature distinguishes them during filtering.
	decoys := make([]*x509.Certificate, 0, maxMembershipChainLen)
	for range maxMembershipChainLen {
		otherRoot := stakingtest.NewRootCA(t, "Test Root CA", stakingtest.DefaultValidity)
		decoys = append(decoys, otherRoot.NewIntermediateCA(t, "Test Nodes CA", stakingtest.DefaultValidity).Certificate())
	}

	// The impostor names our root as its issuer but a subject of its own, so
	// only the impostor could vouch for its child.
	impostor := stakingtest.NewRootCA(t, "Test Root CA", stakingtest.DefaultValidity).NewIntermediateCA(t, "Other Nodes CA", stakingtest.DefaultValidity)
	impostorChild := impostor.NewIntermediateCA(t, "Issuing CA", stakingtest.DefaultValidity)
	onlyIssuer := x509.NewCertPool()
	onlyIssuer.AddCert(intermediate.Certificate())

	tests := []struct {
		name     string
		chain    []*x509.Certificate
		wantPool *x509.CertPool
		wantErr  error
	}{
		{
			name:  "P-384 CA key",
			chain: chainWithCAKey(ecdsa.GenerateKey(elliptic.P384(), rand.Reader)),
		},
		{
			name:  "RSA-2048 CA key",
			chain: chainWithCAKey(rsa.GenerateKey(rand.Reader, 2048)),
		},
		{
			name:    "P-521 CA key",
			chain:   chainWithCAKey(ecdsa.GenerateKey(elliptic.P521(), rand.Reader)),
			wantErr: errCAKeyNotAllowed,
		},
		{
			name:    "RSA-1024 CA key",
			chain:   chainWithCAKey(rsa.GenerateKey(rand.Reader, 1024)),
			wantErr: errCAKeyNotAllowed,
		},
		{
			name:    "Ed25519 CA key",
			chain:   chainWithCAKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)), nil),
			wantErr: errCAKeyNotAllowed,
		},
		{
			name:    "decoys past the length limit",
			chain:   slices.Concat(chain[:1], decoys, chain[1:]),
			wantErr: errChainTooLong,
		},
		{
			name:     "decoys at the length limit stay out of the pool",
			chain:    slices.Concat(chain[:1], decoys[:maxMembershipChainLen-2], chain[1:]),
			wantPool: onlyIssuer,
		},
		{
			name:     "an impostor under the root's name cannot vouch for its child",
			chain:    append(chain, impostor.Certificate(), impostorChild.Certificate()),
			wantPool: onlyIssuer,
		},
		{
			name:     "another encoding of the issuer stays out of the pool",
			chain:    append(chain, reencoded(t, intermediate.Certificate())),
			wantPool: onlyIssuer,
		},
		{
			name:     "a leaf the root issued cannot be an intermediate",
			chain:    append(chain, stakingtest.NodeChain(t, root, "rpc-06", testLeafValidity)[0]),
			wantPool: onlyIssuer,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ca.Certify(tt.chain)
			require.ErrorIs(t, err, tt.wantErr)
			if tt.wantPool != nil {
				require.True(t, tt.wantPool.Equal(ca.intermediates(tt.chain[1:])))
			}
		})
	}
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
	root, intermediate := stakingtest.NewPKI(t)
	revokedChain := stakingtest.NodeChain(t, intermediate, "rpc-01", testLeafValidity)
	keptChain := stakingtest.NodeChain(t, intermediate, "rpc-02", testLeafValidity)
	// The node a revocation targets holds its own key, so it can always present
	// a re-encoded twin under a new node ID. A list must still catch it.
	leafTwin := []*x509.Certificate{reencoded(t, revokedChain[0]), revokedChain[1]}
	intermediateTwin := []*x509.Certificate{keptChain[0], reencoded(t, keptChain[1])}

	tests := []struct {
		name   string
		caPEM  []byte
		crlPEM []byte
		// members are chains the loaded CA must certify, and revoked the ones it
		// must refuse as revoked.
		members [][]*x509.Certificate
		revoked [][]*x509.Certificate
	}{
		{
			name:    "empty list revokes nothing, so the twins are valid chains",
			caPEM:   root.CertPEM(),
			crlPEM:  crlPEM(t, intermediate, 1),
			members: [][]*x509.Certificate{revokedChain, leafTwin, intermediateTwin},
		},
		{
			name:    "issuing intermediate's list revokes only what it names, by serial",
			caPEM:   root.CertPEM(),
			crlPEM:  crlPEM(t, intermediate, 1, revokedChain[0]),
			members: [][]*x509.Certificate{keptChain},
			revoked: [][]*x509.Certificate{revokedChain, leafTwin},
		},
		{
			name:    "root's list revokes an intermediate and everything under it",
			caPEM:   root.CertPEM(),
			crlPEM:  crlPEM(t, root, 1, intermediate.Certificate()),
			revoked: [][]*x509.Certificate{revokedChain, intermediateTwin},
		},
		{
			name:    "root's list revokes an intermediate that is the trust anchor",
			caPEM:   intermediate.CertPEM(),
			crlPEM:  crlPEM(t, root, 1, intermediate.Certificate()),
			revoked: [][]*x509.Certificate{revokedChain},
		},
		{
			// A list names serials under its own issuer only.
			name:    "root's list cannot revoke a leaf the intermediate issued",
			caPEM:   root.CertPEM(),
			crlPEM:  crlPEM(t, root, 1, revokedChain[0]),
			members: [][]*x509.Certificate{revokedChain},
		},
		{
			name:    "nextUpdate is not enforced",
			caPEM:   root.CertPEM(),
			crlPEM:  intermediate.CRLPEM(t, 1, -time.Minute, revokedChain[0]),
			revoked: [][]*x509.Certificate{revokedChain},
		},
		{
			name:  "two lists under one issuer revoke what either names",
			caPEM: root.CertPEM(),
			crlPEM: slices.Concat(
				crlPEM(t, intermediate, 1, revokedChain[0]),
				crlPEM(t, intermediate, 2, keptChain[0]),
			),
			revoked: [][]*x509.Certificate{revokedChain, keptChain},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require := require.New(t)

			ca, err := ParseMembershipCAWithCRL(tt.caPEM, tt.crlPEM)
			require.NoError(err)
			require.Len(ca.CRLs(), bytes.Count(tt.crlPEM, []byte("-----BEGIN ")))
			for _, chain := range tt.members {
				require.True(verifies(ca, chain))
			}
			for _, chain := range tt.revoked {
				_, err := ca.Certify(chain)
				require.ErrorIs(err, ErrChainRevoked)
			}
		})
	}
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
