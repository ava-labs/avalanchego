// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

//go:generate go tool canoto $GOFILE

import (
	"errors"
	"fmt"
	"slices"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
)

var (
	errSignatureVerificationFailed = errors.New("signature verification failed")
	errSignerNotFound              = errors.New("signer not found in the membership set")
	errFailedToParseSignature      = errors.New("failed to parse signature")
	errUnsupportedKeyType          = errors.New("unsupported key type")
)

var (
	_ common.Signer              = (*Signer)(nil)
	_ common.SignatureVerifier   = (*Verifier)(nil)
	_ common.SignatureAggregator = (*signatureAggregator)(nil)
)

type KeyType uint8

const (
	KeyTypeUndefined KeyType = iota
	KeyTypeBLS
)

type EncodedPublicKey struct {
	Type  KeyType `canoto:"uint,1"`
	Bytes []byte  `canoto:"bytes,2"`

	canotoData canotoData_EncodedPublicKey
}

type EncodedSignature struct {
	Type  KeyType `canoto:"uint,1"`
	Bytes []byte  `canoto:"bytes,2"`

	canotoData canotoData_EncodedSignature
}

// SignFunc is a function that signs a message and returns the signature, the key type, and an error if any.
type SignFunc func(msg []byte) ([]byte, KeyType, error)

// Signer signs messages encoded with the provided ChainID and NetworkID.
// using the Sign function.
type Signer struct {
	chainID   ids.ID
	networkID uint32
	// sign is passed in in case we want to support both software and hardware signing.
	sign SignFunc
}

// Sign returns a signature on the given message using BLS signature scheme.
// It encodes the message to sign with the chain ID, and network ID,
func (s *Signer) Sign(message []byte) (common.SignatureBytes, error) {
	message2Sign := encodeMessageToSign(message, s.chainID, s.networkID)

	sig, keyType, err := s.sign(message2Sign)
	if err != nil {
		return nil, err
	}

	signature := EncodedSignature{
		Type:  keyType,
		Bytes: sig,
	}

	return signature.MarshalCanoto(), nil
}

type Verifier struct {
	networkID uint32
	chainID   ids.ID
}

func NewAuth(config *Config) (Signer, Verifier, error) {
	verifier := Verifier{
		networkID: config.Ctx.NetworkID,
		chainID:   config.Ctx.ChainID,
	}

	s := Signer{
		chainID:   config.Ctx.ChainID,
		networkID: config.Ctx.NetworkID,
		sign:      config.Sign,
	}

	return s, verifier, nil
}

type encodedSimplexSignedPayload struct {
	NetworkID uint32 `canoto:"uint,1"`
	ChainID   ids.ID `canoto:"fixed bytes,2"`
	Message   []byte `canoto:"bytes,3"`

	canotoData canotoData_encodedSimplexSignedPayload
}

func encodeMessageToSign(message []byte, chainID ids.ID, networkID uint32) []byte {
	encodedSimplexMessage := encodedSimplexSignedPayload{
		Message:   message,
		ChainID:   chainID,
		NetworkID: networkID,
	}
	return encodedSimplexMessage.MarshalCanoto()
}

func (v Verifier) VerifySignature(message []byte, signature common.SignatureBytes, publicKey common.PublicKeyBytes) error {
	var encodedSig EncodedSignature
	if err := encodedSig.UnmarshalCanoto(signature); err != nil {
		return fmt.Errorf("%w: %w", errFailedToParseSignature, err)
	}

	// An empty input decodes into a zero valued signature, so we must reject it explicitly.
	if encodedSig.Type == KeyTypeUndefined || len(encodedSig.Bytes) == 0 {
		return fmt.Errorf("%w: signature is empty or has an undefined type", errFailedToParseSignature)
	}

	var encodedPK EncodedPublicKey
	if err := encodedPK.UnmarshalCanoto(publicKey); err != nil {
		return fmt.Errorf("%w: %w", errInvalidPK, err)
	}

	if encodedSig.Type != encodedPK.Type {
		return fmt.Errorf("%w: signature type %d does not match public key type %d", errInvalidSignature, encodedSig.Type, encodedPK.Type)
	}

	message2Verify := encodeMessageToSign(message, v.chainID, v.networkID)

	return verifyEncodedSignature(message2Verify, encodedPK, encodedSig)
}

func verifyEncodedSignature(message2Verify []byte, encodedPK EncodedPublicKey, encodedSig EncodedSignature) error {
	switch encodedPK.Type {
	case KeyTypeBLS:
		return verifyBLSSignature(message2Verify, encodedPK, encodedSig)
	default:
		return fmt.Errorf("%w: %d", errUnsupportedKeyType, encodedPK.Type)
	}
}

func verifyBLSSignature(message []byte, encodedPK EncodedPublicKey, encodedSig EncodedSignature) error {
	pk, err := bls.PublicKeyFromCompressedBytes(encodedPK.Bytes)
	if err != nil {
		return fmt.Errorf("%w: %w", errInvalidPK, err)
	}

	sig, err := bls.SignatureFromBytes(encodedSig.Bytes)
	if err != nil {
		return fmt.Errorf("%w: %w", errFailedToParseSignature, err)
	}

	if !bls.Verify(pk, sig, message) {
		return errSignatureVerificationFailed
	}

	return nil
}

// signatureAggregator aggregates signatures into a quorum certificate.
// It only packages signatures: whether the signers form a quorum is decided by the caller.
type signatureAggregator struct {
	networkID uint32
	chainID   ids.ID
}

func newSignatureAggregator(networkID uint32, chainID ids.ID) *signatureAggregator {
	return &signatureAggregator{
		networkID: networkID,
		chainID:   chainID,
	}
}

// Aggregate aggregates [signatures] from members of [nodes] into a quorum certificate.
// Duplicate signatures from the same signer are dropped,
// and an error is returned if any signer is not in [nodes].
//
// Neither the signatures nor the quorum are verified: the caller is expected to have checked both.
func (a *signatureAggregator) Aggregate(nodes common.Nodes, signatures []common.Signature) (common.QuorumCertificate, error) {
	// Drop duplicate signatures from the same signer, so no signer is included twice.
	signatures = deduplicateSignatures(signatures)
	if err := ensureSignersInMembershipSet(signersFromSignatures(signatures), nodes); err != nil {
		return nil, err
	}

	// A quorum certificate lists its signers in strictly increasing order.
	signatures = slices.Clone(signatures)
	slices.SortFunc(signatures, func(x, y common.Signature) int {
		return x.Signer.Compare(y.Signer)
	})

	sigs, err := encodeSignatures(signatures)
	if err != nil {
		return nil, err
	}

	return newQC(a.networkID, a.chainID, signersFromSignatures(signatures), sigs), nil
}

// ensureSignersInMembershipSet returns an error if any of the given signers is not in [nodes].
func ensureSignersInMembershipSet(signers []common.NodeID, nodes common.Nodes) error {
	members := nodesByNodeID(nodes)
	for _, signer := range signers {
		if _, exists := members[signer]; !exists {
			return fmt.Errorf("%w: %s", errSignerNotFound, signer)
		}
	}
	return nil
}

// encodeSignatures parses the given signatures.
func encodeSignatures(signatures []common.Signature) ([]EncodedSignature, error) {
	sigs := make([]EncodedSignature, 0, len(signatures))
	for _, signature := range signatures {
		var encodedSignature EncodedSignature
		if err := encodedSignature.UnmarshalCanoto(signature.Value); err != nil {
			return nil, fmt.Errorf("%w: %w", errFailedToParseSignature, err)
		}
		sigs = append(sigs, encodedSignature)
	}
	return sigs, nil
}
