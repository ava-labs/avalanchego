// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package subnets

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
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
	// maxMembershipChainLen bounds the work a peer's chain can cause: path
	// building checks a signature against every candidate parent the chain
	// offers. Real chains are two or three certificates.
	maxMembershipChainLen = 8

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
	roots *x509.CertPool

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
		certs int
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
		certs++
	}
	if certs == 0 {
		return nil, errNoMembershipCACertificates
	}
	return &MembershipCA{roots: roots}, nil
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
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}
	if len(chain) > 1 {
		opts.Intermediates = x509.NewCertPool()
		for _, cert := range chain[1:] {
			opts.Intermediates.AddCert(cert)
		}
	}

	return chain[0].Verify(opts)
}

// isAllowedCAKey accepts the staking keys, ECDSA P-256 and well-formed
// RSA-2048/4096, and ECDSA P-384, which CAs commonly hold. The peer picks the
// keys path building checks signatures against, so a costlier key would
// multiply the cost of every check.
func isAllowedCAKey(cert *x509.Certificate) bool {
	switch key := cert.PublicKey.(type) {
	case *ecdsa.PublicKey:
		return key.Curve == elliptic.P256() || key.Curve == elliptic.P384()
	case *rsa.PublicKey:
		return staking.ValidateRSAPublicKeyIsWellFormed(key) == nil
	default:
		return false
	}
}
