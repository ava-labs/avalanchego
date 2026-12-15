// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

//go:generate go tool canoto $GOFILE

import (
	"errors"
	"fmt"
	"sync"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/set"
)

var (
	_ common.QuorumCertificate = (*QC)(nil)
	_ common.QCDeserializer    = (*QCDeserializer)(nil)

	errFailedToParseQC      = errors.New("failed to parse quorum certificate")
	errUnexpectedSigners    = errors.New("unexpected number/weight of signers in quorum certificate")
	errInvalidPK            = errors.New("failed parsing public key")
	errInvalidSignature     = errors.New("failed parsing signature")
	errSignersNotIncreasing = errors.New("signers of quorum certificate are not in strictly increasing order")
)

// QC represents a quorum certificate in the Simplex consensus protocol.
//
// A QC lists its signers explicitly, so it can be parsed without knowing the validator set it was created by.
// The validator set is only needed to verify it.
type QC struct {
	chainID   ids.ID
	networkID uint32

	// signers and signatures are parallel: signatures[i] was produced by signers[i].
	signers    common.NodeIDs
	signatures []EncodedSignature

	serializedQC []byte
}

// canotoQC is the Canoto representation of a quorum certificate.
type canotoQC struct {
	// Signatures are sorted by their signers in strictly increasing order,
	// which makes the encoding canonical and rules out duplicate signers.
	Signatures []canotoQCSignature `canoto:"repeated value,1"`

	canotoData canotoData_canotoQC
}

// canotoQCSignature is a signature in a quorum certificate, along with the node that produced it.
type canotoQCSignature struct {
	SignerShortID ids.ShortID      `canoto:"fixed bytes,1"`
	SignerLongID  [32]byte         `canoto:"fixed bytes,2"`
	Signature     EncodedSignature `canoto:"value,3"`

	canotoData canotoData_canotoQCSignature
}

// newQC creates a quorum certificate from [signers] and their [signatures].
// The signers must be in strictly increasing order.
func newQC(
	networkID uint32,
	chainID ids.ID,
	signers common.NodeIDs,
	signatures []EncodedSignature,
) *QC {
	serializedQC := canotoQC{
		Signatures: make([]canotoQCSignature, len(signers)),
	}
	for i, signer := range signers {
		serializedQC.Signatures[i] = canotoQCSignature{
			SignerShortID: signer.ShortID,
			SignerLongID:  signer.LongID,
			Signature:     signatures[i],
		}
	}

	return &QC{
		networkID:    networkID,
		chainID:      chainID,
		signers:      signers,
		signatures:   signatures,
		serializedQC: serializedQC.MarshalCanoto(),
	}
}

// Signers returns the list of signers for the quorum certificate.
func (qc *QC) Signers() []common.NodeID {
	return qc.signers
}

// Bytes serializes the quorum certificate into bytes.
func (qc *QC) Bytes() []byte {
	return qc.serializedQC
}

// Size returns the size of the serialized quorum certificate in bytes.
func (qc *QC) Size() int {
	return len(qc.serializedQC)
}

// Verify checks that the signers of the quorum certificate are members of [nodes] that form a quorum,
// and that each of their signatures over [msg] is valid.
func (qc *QC) Verify(msg []byte, nodes common.Nodes) error {
	nodesByNodeID, err := verifySignersFormQuorum(qc.signers, nodes)
	if err != nil {
		return err
	}

	message2Verify := encodeMessageToSign(msg, qc.chainID, qc.networkID)

	verificationTasks, err := allocateVerificationTasks(qc.signers, qc.signatures, nodesByNodeID)
	if err != nil {
		return err
	}

	return runVerificationTasks(verificationTasks, message2Verify)
}

// runVerificationTasks runs the given verification tasks in parallel against [message2Verify],
// and returns an error if any of them fails verification.
func runVerificationTasks(verificationTasks []func([]byte) error, message2Verify []byte) error {
	results := make(chan error, len(verificationTasks))

	var wg sync.WaitGroup
	for _, verifySignature := range verificationTasks {
		wg.Go(func() {
			results <- verifySignature(message2Verify)
		})
	}

	wg.Wait()
	close(results)

	for err := range results {
		if err != nil {
			return fmt.Errorf("%w: %w", errSignatureVerificationFailed, err)
		}
	}

	return nil
}

// verifySignersFormQuorum ensures that the signers are in the membership set and that their total weight
// meets the quorum threshold. It returns the nodes indexed by their node IDs.
func verifySignersFormQuorum(signers common.NodeIDs, nodes common.Nodes) (map[common.NodeID]common.Node, error) {
	nodesByNodeID := nodesByNodeID(nodes)

	// Ensure that the signers are in the membership set.
	for _, signer := range signers {
		if _, exists := nodesByNodeID[signer]; !exists {
			return nil, fmt.Errorf("%w: %s", errSignerNotFound, signer)
		}
	}

	quorum := common.NewQuorumChecker(nodes)
	if !quorum.IsQuorum(signers) {
		return nil, fmt.Errorf("%w: signers carry weight %d out of %d, which is not a quorum",
			errUnexpectedSigners, quorum.WeightOf(signers), quorum.TotalWeight())
	}

	return nodesByNodeID, nil
}

// allocateVerificationTasks pairs each signer's public key with its corresponding signature,
// and returns a slice of functions that can be called to verify each signature against the message.
func allocateVerificationTasks(
	signers common.NodeIDs,
	signatures []EncodedSignature,
	nodesByNodeID map[common.NodeID]common.Node,
) ([]func([]byte) error, error) {
	verificationTasks := make([]func([]byte) error, 0, len(signers))

	for i, signer := range signers {
		node, exists := nodesByNodeID[signer]
		if !exists {
			// This should never happen because we already checked that the signers are in the membership set above,
			// but we anyway need to lookup the node to get its public key,
			// so there is no harm in making sure the node is not the zero value.
			return nil, fmt.Errorf("%w: %s", errSignerNotFound, signer)
		}

		signature := signatures[i]

		var pk EncodedPublicKey
		if err := pk.UnmarshalCanoto(node.PK); err != nil {
			return nil, fmt.Errorf("%w: signer %s: %w", errInvalidPK, signer, err)
		}

		if signature.Type != pk.Type {
			return nil, fmt.Errorf("%w: expected signature type %d for signer %s but got %d", errInvalidSignature, pk.Type, signer, signature.Type)
		}

		verificationTasks = append(verificationTasks, func(message []byte) error {
			return verifyEncodedSignature(message, pk, signature)
		})
	}

	return verificationTasks, nil
}

func nodesByNodeID(nodes common.Nodes) map[common.NodeID]common.Node {
	nodesByNodeID := make(map[common.NodeID]common.Node, len(nodes))
	for _, node := range nodes {
		nodesByNodeID[node.Id] = node
	}
	return nodesByNodeID
}

type QCDeserializer struct {
	networkID uint32
	chainID   ids.ID
}

// DeserializeQuorumCertificate deserializes a quorum certificate from bytes.
// It does not verify the quorum certificate: see [QC.Verify].
func (d *QCDeserializer) DeserializeQuorumCertificate(qcBytes []byte) (common.QuorumCertificate, error) {
	var canotoQC canotoQC
	if err := canotoQC.UnmarshalCanoto(qcBytes); err != nil {
		return nil, fmt.Errorf("%w: %w", errFailedToParseQC, err)
	}

	signers := make(common.NodeIDs, len(canotoQC.Signatures))
	signatures := make([]EncodedSignature, len(canotoQC.Signatures))
	for i, signature := range canotoQC.Signatures {
		signers[i] = common.NodeID{
			ShortID: signature.SignerShortID,
			LongID:  signature.SignerLongID,
		}
		signatures[i] = signature.Signature

		if i > 0 && signers[i-1].Compare(signers[i]) >= 0 {
			return nil, fmt.Errorf("%w: %s is not after %s", errSignersNotIncreasing, signers[i], signers[i-1])
		}
	}

	return newQC(d.networkID, d.chainID, signers, signatures), nil
}

// deduplicateSignatures returns the signatures with at most one signature per signer,
// keeping the first signature seen for each signer and preserving order.
func deduplicateSignatures(signatures []common.Signature) []common.Signature {
	var res []common.Signature
	uniqueSigners := set.NewSet[common.NodeID](len(signatures))
	for _, signature := range signatures {
		signer := signature.Signer
		if uniqueSigners.Contains(signer) {
			continue
		}
		uniqueSigners.Add(signer)
		res = append(res, signature)
	}
	return res
}

func signersFromSignatures(signatures []common.Signature) []common.NodeID {
	res := make([]common.NodeID, 0, len(signatures))
	for _, signature := range signatures {
		res = append(res, signature.Signer)
	}
	return res
}
