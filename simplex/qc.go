// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

//go:generate go tool canoto $GOFILE

import (
	"bytes"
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

	errFailedToParseQC       = errors.New("failed to parse quorum certificate")
	errUnexpectedSigners     = errors.New("unexpected number/weight of signers in quorum certificate")
	errInvalidPK             = errors.New("failed parsing public key")
	errInvalidSignature      = errors.New("failed parsing signature")
	errEncodingMessageToSign = errors.New("failed to encode message to sign")
	errInvalidBitSet         = errors.New("bitset is invalid")
	errFailedToFilterSigners = errors.New("failed to filter signers")
)

// QC represents a quorum certificate in the Simplex consensus protocol.
type QC struct {
	chainID   ids.ID
	networkID uint32

	signerMask set.Bits
	signers    common.NodeIDs

	serializedQC []byte
}

// CanotoQC is the Canoto representation of a quorum certificate
type canotoQC struct {
	Signatures []EncodedSignature `canoto:"repeated value,1"`
	Signers    []byte             `canoto:"bytes,2"`

	canotoData canotoData_canotoQC
}

func newQC(
	networkID uint32,
	chainID ids.ID,
	signers common.NodeIDs,
	signerMask set.Bits,
	sigs []EncodedSignature,
) *QC {
	qc := &QC{
		networkID:  networkID,
		chainID:    chainID,
		signers:    signers,
		signerMask: signerMask,
	}

	serializedQC := canotoQC{
		Signatures: sigs,
		Signers:    signerMask.Bytes(),
	}

	qc.serializedQC = serializedQC.MarshalCanoto()

	return qc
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

// Verify checks if the quorum certificate is valid by verifying the aggregated signature against the signers' public keys.
func (qc *QC) Verify(msg []byte, nodes common.Nodes) error {
	signers, err := nodesFromBitmask(qc.signerMask, nodes.NodeIDs())
	if err != nil {
		return fmt.Errorf("%w: %w", errInvalidBitSet, err)
	}

	var serializedQC canotoQC
	if err := serializedQC.UnmarshalCanoto(qc.serializedQC); err != nil {
		return fmt.Errorf("%w: %w", errFailedToParseQC, err)
	}

	nodesByNodeID, err := verifySignersFormQuorum(signers, nodes)
	if err != nil {
		return err
	}

	if len(serializedQC.Signatures) != len(signers) {
		return fmt.Errorf("%w: expected %d signatures but got %d", errUnexpectedSigners, len(signers), len(serializedQC.Signatures))
	}

	message2Verify, err := encodeMessageToSign(msg, qc.chainID, qc.networkID)
	if err != nil {
		return fmt.Errorf("%w: %w", errEncodingMessageToSign, err)
	}

	verificationTasks, err := allocateVerificationTasks(signers, serializedQC.Signatures, nodesByNodeID)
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
	totalWeight := sumWeights(nodes)
	quorumWeight := common.Quorum(totalWeight)

	nodesByNodeID := nodesByNodeID(nodes)

	// Ensure that the signers are in the membership set and calculate their total weight.
	weightOfSigners, err := computeWeightOfSigners(signers, nodesByNodeID)
	if err != nil {
		return nil, err
	}

	stakeOrNodes := stakeOrNodes(nodes, totalWeight)

	if weightOfSigners < quorumWeight {
		return nil, fmt.Errorf("%w: expected signatures from %d %s but got %d out of %d", errUnexpectedSigners, quorumWeight, stakeOrNodes, weightOfSigners, totalWeight)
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

func computeWeightOfSigners(signers common.NodeIDs, nodesByNodeID map[common.NodeID]common.Node) (uint64, error) {
	var weightOfSigners uint64
	for _, signer := range signers {
		node, exists := nodesByNodeID[signer]
		if !exists {
			return 0, fmt.Errorf("%w: %s", errSignerNotFound, signer)
		}
		weightOfSigners += node.Weight
	}
	return weightOfSigners, nil
}

func stakeOrNodes(nodes common.Nodes, totalWeight uint64) string {
	stakeOrNodes := "nodes"

	if uint64(len(nodes)) < totalWeight {
		stakeOrNodes = "stake"
	}
	return stakeOrNodes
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
	// nodes is the sorted validator set that deserialize *temporarily* decodes signer bitmasks against.
	// It is used by the paths that have no epoch of their own (p2p inbound and storage).
	// This will be removed later.
	nodes common.NodeIDs
}

// deserialize deserializes a quorum certificate against the deserializer's own validator set.
func (d *QCDeserializer) deserialize(qcBytes []byte) (common.QuorumCertificate, error) {
	return d.DeserializeQuorumCertificate(qcBytes, d.nodes)
}

// DeserializeQuorumCertificate deserializes a quorum certificate from bytes.
func (d *QCDeserializer) DeserializeQuorumCertificate(qcBytes []byte, nodes common.NodeIDs) (common.QuorumCertificate, error) {
	var canotoQC canotoQC
	if err := canotoQC.UnmarshalCanoto(qcBytes); err != nil {
		return nil, fmt.Errorf("%w: %w", errFailedToParseQC, err)
	}

	signerIndices := set.BitsFromBytes(canotoQC.Signers)

	// Check the encoding of the bitmask is canonical.
	if !bytes.Equal(signerIndices.Bytes(), canotoQC.Signers) {
		return nil, errInvalidBitSet
	}

	signers, err := nodesFromBitmask(signerIndices, nodes)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errFailedToFilterSigners, err)
	}

	return newQC(d.networkID, d.chainID, signers, signerIndices, canotoQC.Signatures), nil
}

// nodesFromBitmask returns the nodeIDs in nodeIDs whose
// bit is set to 1 in indices.
//
// Returns an error if indices references an unknown node.
func nodesFromBitmask(
	bitmask set.Bits,
	nodeIDs common.NodeIDs,
) (common.NodeIDs, error) {
	// Verify that all alleged signers exist
	if bitmask.BitLen() > len(nodeIDs) {
		return nil, fmt.Errorf(
			"%w: highest signer index (%d) >= number of validators (%d)",
			errNodeNotFound,
			bitmask.BitLen()-1, // -1 to convert from length to index
			len(nodeIDs),
		)
	}

	result := make(common.NodeIDs, 0, len(nodeIDs))
	for i, nodeID := range nodeIDs {
		if !bitmask.Contains(i) {
			continue
		}

		result = append(result, nodeID)
	}
	return result, nil
}

func sumWeights(nodes []common.Node) uint64 {
	var sum uint64
	for _, node := range nodes {
		sum += node.Weight
	}
	return sum
}

func nodeIDsToWeights(nodes []common.Node) map[common.NodeID]uint64 {
	var res = make(map[common.NodeID]uint64, len(nodes))
	for _, node := range nodes {
		res[node.Id] = node.Weight
	}
	return res
}

func nodeIDsToIndex(nodes []common.Node) map[common.NodeID]int {
	var res = make(map[common.NodeID]int, len(nodes))
	for i, node := range nodes {
		res[node.Id] = i
	}
	return res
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
