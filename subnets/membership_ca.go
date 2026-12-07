// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package subnets

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"time"

	"github.com/ava-labs/avalanchego/staking"
	"github.com/ava-labs/avalanchego/utils/set"
)

const (
	// Count the leaf and all peer-sent CAs, including decoys. Even with
	// filtering, each can cost a signature check per matching issuer.
	// A member normally sends just the leaf and its issuing CA.
	maxMembershipChainLen = 5

	certificatePEMType = "CERTIFICATE"
	crlPEMType         = "X509 CRL"
)

var (
	errNoMembershipCACertificates = errors.New("membership CA holds no certificates")
	errMalformedMembershipCA      = errors.New("malformed membership CA")
	errUndecodedPEM               = errors.New("holds a PEM block that does not decode")
	errNoChain                    = errors.New("no certificate chain")
	errChainTooLong               = errors.New("certificate chain is too long")
	errCAKeyNotAllowed            = errors.New("CA certificate holds a key that is not allowed")

	errNoMembershipCRLs               = errors.New("membership CRL holds no revocation lists")
	errMalformedMembershipCRL         = errors.New("malformed membership CRL")
	errCriticalMembershipCRLExtension = errors.New("list has a critical extension, such as a partition or delta marker")

	// ErrChainRevoked is what [MembershipCA.Certify] returns for a chain that
	// verifies only through certificates a revocation list names.
	ErrChainRevoked = errors.New("every certification path holds a revoked certificate")
)

// issuerSerial names a certificate by its issuer and serial, which the
// issuer signed, so a certificate cannot shed a revocation by being re-encoded.
type issuerSerial struct {
	issuer, serial string //nolint:unused // It is used as a set key
}

func newIssuerSerial(rawIssuer []byte, serial *big.Int) issuerSerial {
	return issuerSerial{issuer: string(rawIssuer), serial: serial.String()}
}

// MembershipCA holds the roots a peer's staking certificate chain may verify
// against to be a member of the subnet that declares it, whether or not it
// validates that subnet. Several roots stage a root rotation.
type MembershipCA struct {
	// Keep the certificates for the top-down walk. CertPool doesn't expose them.
	roots     *x509.CertPool
	rootCerts []*x509.Certificate

	// revoked holds the certificates the lists revoke; crls keeps the lists
	// for the startup log. Both are set by [ParseMembershipCAWithCRL] only.
	revoked set.Set[issuerSerial]
	crls    []*x509.RevocationList
}

// CRLs returns the revocation lists applied to the roots.
func (c *MembershipCA) CRLs() []*x509.RevocationList {
	return c.crls
}

// ParseMembershipCA builds a MembershipCA from the "CERTIFICATE" blocks of
// [pemBytes], skipping any other block. The operator verifies the file before
// installing it, so only a file without a certificate, or with a block that
// does not decode or parse, is refused. Damage that still parses, or a cut
// between blocks, shows only in the file's SHA-256.
func ParseMembershipCA(pemBytes []byte) (*MembershipCA, error) {
	if err := checkPEMComplete(pemBytes); err != nil {
		return nil, fmt.Errorf("membership CA %w", err)
	}
	// Not roots.AppendCertsFromPEM: it skips a certificate that does not
	// parse, which would drop a root.
	var (
		roots = x509.NewCertPool()
		certs []*x509.Certificate
	)
	for block, rest := pem.Decode(pemBytes); block != nil; block, rest = pem.Decode(rest) {
		if block.Type != certificatePEMType {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errMalformedMembershipCA, err)
		}
		roots.AddCert(cert)
		certs = append(certs, cert)
	}
	if len(certs) == 0 {
		return nil, errNoMembershipCACertificates
	}
	return &MembershipCA{roots: roots, rootCerts: certs}, nil
}

// ParseMembershipCAWithCRL is [ParseMembershipCA], also refusing every chain
// through a certificate revoked by an "X509 CRL" block of [crlPEM]. Like the
// roots, the lists are operator-verified, so their signatures are not checked.
// nextUpdate is not enforced: refusing a stale list would re-admit everything
// on it.
func ParseMembershipCAWithCRL(caPEM, crlPEM []byte) (*MembershipCA, error) {
	ca, err := ParseMembershipCA(caPEM)
	if err != nil {
		return nil, err
	}
	if err := checkPEMComplete(crlPEM); err != nil {
		return nil, fmt.Errorf("%w: %w", errMalformedMembershipCRL, err)
	}

	ca.revoked = set.Set[issuerSerial]{}
	for block, rest := pem.Decode(crlPEM); block != nil; block, rest = pem.Decode(rest) {
		if block.Type != crlPEMType {
			continue
		}
		list, err := parseRevocationList(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errMalformedMembershipCRL, err)
		}
		for _, entry := range list.RevokedCertificateEntries {
			ca.revoked.Add(newIssuerSerial(list.RawIssuer, entry.SerialNumber))
		}
		ca.crls = append(ca.crls, list)
	}
	if len(ca.crls) == 0 {
		return nil, errNoMembershipCRLs
	}
	return ca, nil
}

// parseRevocationList refuses a list with a critical extension: crypto/x509
// processes none, and the ones in use mark a list as only part of what its
// issuer revoked, so taking it as the whole would re-admit the rest.
func parseRevocationList(der []byte) (*x509.RevocationList, error) {
	list, err := x509.ParseRevocationList(der)
	if err != nil {
		return nil, err
	}
	for _, extension := range list.Extensions {
		if extension.Critical {
			return nil, fmt.Errorf("%w: %s", errCriticalMembershipCRLExtension, extension.Id)
		}
	}
	return list, nil
}

// checkPEMComplete refuses a file that encoding/pem would silently shorten: it
// skips a block it cannot decode, which would drop a root or a list.
func checkPEMComplete(pemBytes []byte) error {
	var blocks int
	for block, rest := pem.Decode(pemBytes); block != nil; block, rest = pem.Decode(rest) {
		blocks++
	}
	if blocks != bytes.Count(pemBytes, []byte("-----BEGIN ")) {
		return errUndecodedPEM
	}
	return nil
}

// Certify returns when membership expires if [chain], leaf first, holds a
// valid certification path from its first certificate to one of the roots
// through no revoked certificate, and why it does not otherwise. Membership
// lasts while any such path is valid, so it expires with the last of them.
func (c *MembershipCA) Certify(chain []*x509.Certificate) (time.Time, error) {
	paths, err := c.verifiedChains(chain)
	if err != nil {
		return time.Time{}, err
	}
	var expiresAt time.Time
	for _, verifiedChain := range paths {
		if c.isRevoked(verifiedChain) {
			continue
		}
		if chainExpiresAt := earliestExpiry(verifiedChain); chainExpiresAt.After(expiresAt) {
			expiresAt = chainExpiresAt
		}
	}
	if expiresAt.IsZero() {
		return time.Time{}, ErrChainRevoked
	}
	return expiresAt, nil
}

func earliestExpiry(chain []*x509.Certificate) time.Time {
	return slices.MinFunc(chain, func(a, b *x509.Certificate) int {
		return a.NotAfter.Compare(b.NotAfter)
	}).NotAfter
}

func (c *MembershipCA) isRevoked(verifiedChain []*x509.Certificate) bool {
	for _, cert := range verifiedChain {
		if c.revoked.Contains(newIssuerSerial(cert.RawIssuer, cert.SerialNumber)) {
			return true
		}
	}
	return false
}

// verifiedChains returns the chains [chain] builds to the roots, ignoring
// revocation.
func (c *MembershipCA) verifiedChains(chain []*x509.Certificate) ([][]*x509.Certificate, error) {
	switch {
	// Without roots, crypto/x509 would verify against the system's instead.
	case c.roots == nil:
		return nil, errNoMembershipCACertificates
	case len(chain) == 0:
		return nil, errNoChain
	case len(chain) > maxMembershipChainLen:
		return nil, fmt.Errorf("%w: %d certificates", errChainTooLong, len(chain))
	}
	// The leaf's key verifies nothing during path building, and staking
	// already restricts it.
	for _, cert := range chain[1:] {
		if !isAllowedCAKey(cert) {
			return nil, fmt.Errorf("%w: %s", errCAKeyNotAllowed, cert.Subject)
		}
	}

	opts := x509.VerifyOptions{
		Roots: c.roots,
		// Membership is not a hostname or role claim, so any EKU is acceptable.
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
		Intermediates: c.intermediates(chain[1:]),
	}

	return chain[0].Verify(opts)
}

// intermediates walks down from the roots so that Verify, which walks up
// from the leaf, never checks signatures with keys vouched for only by the
// peer. Verify still enforces the constraints on the full path.
func (c *MembershipCA) intermediates(certs []*x509.Certificate) *x509.CertPool {
	pool := x509.NewCertPool()
	parents := slices.Clone(c.rootCerts)
	for i := 0; i < len(parents); i++ {
		for _, cert := range certs {
			if !cert.IsCA || !bytes.Equal(cert.RawIssuer, parents[i].RawSubject) {
				continue
			}
			// Another encoding of a vouched certificate adds no path.
			if slices.ContainsFunc(parents, func(p *x509.Certificate) bool {
				return bytes.Equal(p.RawTBSCertificate, cert.RawTBSCertificate)
			}) {
				continue
			}
			if cert.CheckSignatureFrom(parents[i]) == nil {
				pool.AddCert(cert)
				parents = append(parents, cert)
			}
		}
	}
	return pool
}

// isAllowedCAKey bounds the cost of checking signatures with a peer-sent
// CA key. In addition to the staking keys, allow P-384, common among CAs. An
// ML-DSA check costs the same for every key of a parameter set.
func isAllowedCAKey(cert *x509.Certificate) bool {
	switch key := cert.PublicKey.(type) {
	case *ecdsa.PublicKey:
		return key.Curve == elliptic.P256() || key.Curve == elliptic.P384()
	case *rsa.PublicKey:
		return staking.ValidateRSAPublicKeyIsWellFormed(key) == nil
	case *mldsa.PublicKey:
		return true
	default:
		return false
	}
}
