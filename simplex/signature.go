// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

//go:generate go tool canoto $GOFILE

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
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
	_ common.SignatureAggregator = (*SignatureAggregator)(nil)
)

// SignFunc is a function that signs a message and returns the signature, the key type, and an error if any.
type SignFunc func(msg []byte) ([]byte, metadata.KeyType, error)

// Signer signs messages encoded with the provided ChainID and NetworkID.
// using the Sign function.
type Signer struct {
	chainID   ids.ID
	networkID uint32
	nodeID    metadata.EncodedNodeID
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

	signature := metadata.EncodedSignature{
		NodeID: s.nodeID,
		EncodedCryptoMaterial: metadata.EncodedCryptoMaterial{
			Type:  keyType,
			Bytes: sig,
		},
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
	var encodedSig metadata.EncodedSignature
	if err := encodedSig.UnmarshalCanoto(signature); err != nil {
		return fmt.Errorf("%w: %w", errFailedToParseSignature, err)
	}

	// An empty input decodes into a zero valued signature, so we must reject it explicitly.
	if encodedSig.Type == metadata.KeyTypeUndefined || len(encodedSig.Bytes) == 0 {
		return fmt.Errorf("%w: signature is empty or has an undefined type", errFailedToParseSignature)
	}

	var encodedPK metadata.EncodedPublicKey
	if err := encodedPK.UnmarshalCanoto(publicKey); err != nil {
		return fmt.Errorf("%w: %w", errInvalidPK, err)
	}

	if encodedSig.Type != encodedPK.Type {
		return fmt.Errorf("%w: signature type %d does not match public key type %d", errInvalidSignature, encodedSig.Type, encodedPK.Type)
	}

	message2Verify := encodeMessageToSign(message, v.chainID, v.networkID)

	return verifyEncodedSignature(message2Verify, encodedPK, encodedSig)
}

func verifyEncodedSignature(message2Verify []byte, encodedPK metadata.EncodedPublicKey, encodedSig metadata.EncodedSignature) error {
	switch encodedPK.Type {
	case metadata.KeyTypeBLS:
		return verifyBLSSignature(message2Verify, encodedPK, encodedSig)
	default:
		return fmt.Errorf("%w: %d", errUnsupportedKeyType, encodedPK.Type)
	}
}

func verifyBLSSignature(message []byte, encodedPK metadata.EncodedPublicKey, encodedSig metadata.EncodedSignature) error {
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

// SignatureAggregator aggregates signatures into a quorum certificate.
type SignatureAggregator struct {
	networkID        uint32
	chainID          ids.ID
	nodes            []common.Node
	nodeIDsToWeights map[common.NodeID]uint64
	nodeIDToIndex    map[common.NodeID]int
	quorumWeight     uint64
	totalWeight      uint64
}

func newSignatureAggregator(networkID uint32, chainID ids.ID, nodes []common.Node) *SignatureAggregator {
	totalWeight := sumWeights(nodes)
	quorumWeight := common.Quorum(totalWeight)
	return &SignatureAggregator{
		networkID:        networkID,
		chainID:          chainID,
		nodes:            nodes,
		quorumWeight:     quorumWeight,
		totalWeight:      totalWeight,
		nodeIDsToWeights: nodeIDsToWeights(nodes),
		nodeIDToIndex:    nodeIDsToIndex(nodes),
	}
}

// Aggregate aggregates the provided signatures into a quorum certificate.
// It requires signatures from at least a quorum of validator nodes to succeed.
// If any signature is from a signer not in the membership set, it returns an error.
func (a *SignatureAggregator) Aggregate(signatures []common.Signature) (common.QuorumCertificate, error) {
	// Drop duplicate signatures from the same signer, so no signer is counted twice.
	signatures = deduplicateSignatures(signatures)
	if err := a.ensureSignersInMembershipSet(signersFromSignatures(signatures)); err != nil {
		return nil, err
	}
	signatures = a.sortSignaturesByNodeIndex(signatures)
	signers := signersFromSignatures(signatures)

	// Ensure that the signatures are from a quorum of signers.
	weightOfNodesThatSigned := a.weightOfNodes(signers)
	if weightOfNodesThatSigned < a.quorumWeight {
		return nil, fmt.Errorf("%w: expected signatures from %d %s but got %d out of %d",
			errUnexpectedSigners, a.quorumWeight, stakeOrNodes(a.nodes, a.quorumWeight), weightOfNodesThatSigned, a.totalWeight)
	}

	sigs, err := a.encodeSignatures(signatures)
	if err != nil {
		return nil, err
	}

	return newQC(a.networkID, a.chainID, signers, sigs), nil
}

// ensureSignersInMembershipSet returns an error if any of the given signers is not in the membership set.
func (a *SignatureAggregator) ensureSignersInMembershipSet(signers []common.NodeID) error {
	for _, signer := range signers {
		if _, exists := a.nodeIDToIndex[signer]; !exists {
			return fmt.Errorf("%w: %s", errSignerNotFound, signer)
		}
	}
	return nil
}

// sortSignaturesByNodeIndex returns a copy of the given signatures sorted by the index of their signers in the membership set.
// All signers must be in the membership set.
func (a *SignatureAggregator) sortSignaturesByNodeIndex(signatures []common.Signature) []common.Signature {
	sorted := slices.Clone(signatures)
	slices.SortStableFunc(sorted, func(x, y common.Signature) int {
		return cmp.Compare(a.nodeIDToIndex[x.Signer], a.nodeIDToIndex[y.Signer])
	})
	return sorted
}

// encodeSignatures returns parsed signatures created out of the given signatures.
func (*SignatureAggregator) encodeSignatures(signatures []common.Signature) ([]metadata.EncodedSignature, error) {
	sigs := make([]metadata.EncodedSignature, 0, len(signatures))

	for _, signature := range signatures {
		signer := signature.Signer

		var encodedSignature metadata.EncodedSignature
		if err := encodedSignature.UnmarshalCanoto(signature.Value); err != nil {
			return nil, fmt.Errorf("%w: %w", errFailedToParseSignature, err)
		}

		if encodedSignature.Type == metadata.KeyTypeUndefined || len(encodedSignature.Bytes) == 0 {
			return nil, fmt.Errorf("%w: signature is empty or has an undefined type", errFailedToParseSignature)
		}

		encodedSignature.NodeID = metadata.NewEncodedNodeID(signer)

		sigs = append(sigs, encodedSignature)
	}

	return sigs, nil
}

func (a *SignatureAggregator) weightOfNodes(nodes []common.NodeID) uint64 {
	var weight uint64
	for _, signer := range nodes {
		weight += a.nodeIDsToWeights[signer]
	}
	return weight
}
