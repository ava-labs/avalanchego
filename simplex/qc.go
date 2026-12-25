// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

//go:generate go tool canoto $GOFILE

import (
	"crypto/rand"
	"errors"
	"fmt"
	"sync"

	"github.com/StephenButtolph/canoto"
	"golang.org/x/sync/errgroup"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
	"github.com/ava-labs/avalanchego/utils/set"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
	blst "github.com/supranational/blst/bindings/go"
)

var (
	_ common.QuorumCertificate = (*QC)(nil)
	_ common.QCDeserializer    = (*QCDeserializer)(nil)

	errFailedToParseQC   = errors.New("failed to parse quorum certificate")
	errUnexpectedSigners = errors.New("unexpected number/weight of signers in quorum certificate")
	errInvalidPK         = errors.New("failed parsing public key")
	errInvalidSignature  = errors.New("failed parsing signature")
)

// QC represents a quorum certificate in the Simplex consensus protocol.
type QC struct {
	chainID   ids.ID
	networkID uint32

	signers    common.NodeIDs
	signatures []metadata.EncodedSignature

	serializedQC []byte
}

// CanotoQC is the Canoto representation of a quorum certificate
type canotoQC struct {
	Signatures []metadata.EncodedSignature `canoto:"repeated value,1"`

	canotoData canotoData_canotoQC
}

func newQC(
	networkID uint32,
	chainID ids.ID,
	signers common.NodeIDs,
	sigs []metadata.EncodedSignature,
) *QC {
	qc := &QC{
		networkID:  networkID,
		chainID:    chainID,
		signers:    signers,
		signatures: sigs,
	}

	serializedQC := canotoQC{
		Signatures: sigs,
	}

	qc.serializedQC = serializedQC.MarshalCanoto()

	return qc
}

func (qc *QC) checkDeduplication() error {
	seenSigners := set.NewSet[common.NodeID](len(qc.signatures))
	for _, signature := range qc.signatures {
		signer := signature.NodeID.ToNodeID()
		if seenSigners.Contains(signer) {
			return fmt.Errorf("%w: duplicate signature from signer %s", errUnexpectedSigners, signer)
		}
		seenSigners.Add(signer)
	}
	return nil
}

func (qc *QC) areAllSignaturesBLS() bool {
	allBLS := true
	for _, signature := range qc.signatures {
		if signature.Type != metadata.KeyTypeBLS {
			allBLS = false
			break
		}
	}
	return allBLS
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
	// First thing we check that every signer in the QC is actually a member of the validator set.

	if len(qc.signatures) == 0 {
		return fmt.Errorf("%w: no signatures in quorum certificate", errUnexpectedSigners)
	}

	if len(qc.signatures) != len(qc.signers) {
		return fmt.Errorf("%w: expected %d signatures but got %d", errUnexpectedSigners, len(qc.signers), len(qc.signatures))
	}

	// Signature count cannot be higher than the number of nodes in the validator set.
	// Protect against a malicious node sending us a QC with a large number of signatures to cause a DoS.
	if len(qc.signatures) > len(nodes) {
		return fmt.Errorf("%w: expected at most %d signatures but got %d", errUnexpectedSigners, len(nodes), len(qc.signatures))
	}

	if err := qc.checkDeduplication(); err != nil {
		return err
	}

	var signers common.NodeIDs
	for _, signature := range qc.signatures {
		signers = append(signers, signature.NodeID.ToNodeID())
	}

	nodesByNodeID, err := verifySignersFormQuorum(signers, nodes)
	if err != nil {
		return err
	}

	message2Verify := encodeMessageToSign(msg, qc.chainID, qc.networkID)

	// If all signatures are BLS, we can aggregate them and verify the aggregated signature against the aggregated public key.
	if qc.areAllSignaturesBLS() {
		return verifyAggregatedBLSSignatures(message2Verify, qc.signatures, nodesByNodeID)
	}

	verificationTasks, err := allocateVerificationTasks(signers, qc.signatures, nodesByNodeID)
	if err != nil {
		return err
	}

	return runVerificationTasks(verificationTasks, message2Verify)
}

// verifyAggregatedBLSSignatures parses the given BLS signatures and the public keys of their signers,
// and verifies them all at once against [message2Verify].
func verifyAggregatedBLSSignatures(
	message2Verify []byte,
	encodedSignatures []metadata.EncodedSignature,
	nodesByNodeID map[common.NodeID]common.Node,
) error {
	pairs, err := parseEncodedSignatures(encodedSignatures, nodesByNodeID)
	if err != nil {
		return err
	}

	return pairs.AggregateVerify(message2Verify)
}

// parseEncodedSignatures parses the given signatures and the public keys of their signers in parallel.
// The public key and the signature of each signer are at the same index in the returned pairs.
func parseEncodedSignatures(encodedSignatures []metadata.EncodedSignature, nodesByNodeID map[common.NodeID]common.Node) (*BLSPKSigPairs, error) {
	pairs := &BLSPKSigPairs{
		PKs: make([]bls.PublicKey, len(encodedSignatures)),
		Sig: make([]bls.Signature, len(encodedSignatures)),
	}

	var eg errgroup.Group
	for i, signature := range encodedSignatures {
		eg.Go(func() error {
			pk, sig, err := parseBLSPKSig(signature, nodesByNodeID)
			if err != nil {
				return err
			}

			pairs.PKs[i] = *pk
			pairs.Sig[i] = *sig
			return nil
		})
	}

	if err := eg.Wait(); err != nil {
		return nil, err
	}

	return pairs, nil
}

func parseBLSPKSig(signature metadata.EncodedSignature, nodesByNodeID map[common.NodeID]common.Node) (*bls.PublicKey, *bls.Signature, error) {
	signer := signature.NodeID.ToNodeID()
	node, exists := nodesByNodeID[signer]
	if !exists {
		return nil, nil, fmt.Errorf("%w: %s", errSignerNotFound, signer)
	}

	var encodedPK metadata.EncodedPublicKey
	if err := encodedPK.UnmarshalCanoto(node.PK); err != nil {
		return nil, nil, fmt.Errorf("%w: signer %s: %w", errInvalidPK, signer, err)
	}

	if encodedPK.Type != metadata.KeyTypeBLS {
		return nil, nil, fmt.Errorf("%w: expected public key type %d for signer %s but got %d", errInvalidSignature, metadata.KeyTypeBLS, signer, encodedPK.Type)
	}

	pk, err := bls.PublicKeyFromCompressedBytes(encodedPK.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: signer %s: %w", errInvalidPK, signer, err)
	}

	sig, err := bls.SignatureFromBytes(signature.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: signer %s: %w", errFailedToParseSignature, signer, err)
	}
	return pk, sig, nil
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
	signatures []metadata.EncodedSignature,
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

		var pk metadata.EncodedPublicKey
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

// canotoQCMaxMemoryAmplification bounds the memory that can be allocated when parsing a quorum certificate,
// relative to its serialized size.
const canotoQCMaxMemoryAmplification = 4

type QCDeserializer struct {
	networkID uint32
	chainID   ids.ID
}

// deserialize deserializes a quorum certificate against the deserializer's own validator set.
func (d *QCDeserializer) deserialize(qcBytes []byte) (common.QuorumCertificate, error) {
	return d.DeserializeQuorumCertificate(qcBytes)
}

// DeserializeQuorumCertificate deserializes a quorum certificate from bytes.
func (d *QCDeserializer) DeserializeQuorumCertificate(qcBytes []byte) (common.QuorumCertificate, error) {
	var canotoQC canotoQC
	r := canoto.Reader{
		B:               qcBytes,
		MemoryRemaining: canotoQCMaxMemoryAmplification * uint64(len(qcBytes)),
		DepthLimit:      canoto.DefaultDepthLimit,
	}
	if _, err := canotoQC.UnmarshalCanotoFrom(r); err != nil {
		return nil, fmt.Errorf("%w: %w", errFailedToParseQC, err)
	}

	var signers common.NodeIDs
	for _, signature := range canotoQC.Signatures {
		signers = append(signers, signature.NodeID.ToNodeID())
	}

	return newQC(d.networkID, d.chainID, signers, canotoQC.Signatures), nil
}

func sumWeights(nodes []common.Node) uint64 {
	var sum uint64
	for _, node := range nodes {
		sum += node.Weight
	}
	return sum
}

func nodeIDsToWeights(nodes []common.Node) map[common.NodeID]uint64 {
	res := make(map[common.NodeID]uint64, len(nodes))
	for _, node := range nodes {
		res[node.Id] = node.Weight
	}
	return res
}

func nodeIDsToIndex(nodes []common.Node) map[common.NodeID]int {
	res := make(map[common.NodeID]int, len(nodes))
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

type BLSPKSigPairs struct {
	PKs []bls.PublicKey
	Sig []bls.Signature
}

func (bpsp *BLSPKSigPairs) AggregateVerify(msg []byte) error {
	if len(bpsp.PKs) != len(bpsp.Sig) {
		return fmt.Errorf("%w: public key count (%d) mismatches signature count (%d)", errSignatureVerificationFailed, len(bpsp.PKs), len(bpsp.Sig))
	}

	// Aggregating an empty list with randomness may block forever.
	if len(bpsp.PKs) == 0 {
		return fmt.Errorf("%w: no signatures to verify", errSignatureVerificationFailed)
	}

	scalars := make([]blst.Scalar, len(bpsp.PKs))
	for i := range scalars {
		var randomBytes [blst.BLST_SCALAR_BYTES]byte
		if _, err := rand.Read(randomBytes[:]); err != nil {
			return fmt.Errorf("cannot generate random bytes: %w", err)
		}
		scalars[i].FromBEndian(randomBytes[:])
	}

	var aggPK bls.AggregatePublicKey
	var aggSig bls.AggregateSignature

	if !aggPK.AggregateWithRandomness(bpsp.PKs, scalars, 128, false) {
		// Shouldn't happen, since group check is false as public keys are pre-validated,
		// but let's handle this just for completeness.
		return fmt.Errorf("%w: cannot aggregate public keys", errSignatureVerificationFailed)
	}

	// We do the group check and the point-at-infinity check just in case, because parsing the signature doesn't check that it isn't the point at infinity.
	if !aggSig.AggregateWithRandomness(bpsp.Sig, scalars, 128, true) {
		return fmt.Errorf("%w: cannot aggregate signatures", errSignatureVerificationFailed)
	}

	if !bls.Verify(aggPK.ToAffine(), aggSig.ToAffine(), msg) {
		return errSignatureVerificationFailed
	}

	return nil
}
