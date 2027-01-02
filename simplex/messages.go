// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"fmt"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/graft/simplex/wire"
	"github.com/ava-labs/avalanchego/ids"
)

func newBlockProposal(
	chainID ids.ID,
	msg *common.VerifiedBlockMessage,
) (*wire.Simplex, error) {
	vote := msg.Vote
	sig, err := signatureToP2P(vote.Signature)
	if err != nil {
		return nil, err
	}

	return &wire.Simplex{
		ChainID: chainID[:],
		BlockProposal: &wire.BlockProposal{
			Block: msg.VerifiedBlock.Bytes(),
			Vote: wire.Vote{
				BlockHeader: blockHeaderToP2P(vote.Vote.BlockHeader),
				Signature:   sig,
			},
		},
	}, nil
}

func newVote(
	chainID ids.ID,
	vote *common.Vote,
) (*wire.Simplex, error) {
	sig, err := signatureToP2P(vote.Signature)
	if err != nil {
		return nil, err
	}

	return &wire.Simplex{
		ChainID: chainID[:],
		Vote: &wire.Vote{
			BlockHeader: blockHeaderToP2P(vote.Vote.BlockHeader),
			Signature:   sig,
		},
	}, nil
}

func newEmptyVote(
	chainID ids.ID,
	emptyVote *common.EmptyVote,
) (*wire.Simplex, error) {
	sig, err := signatureToP2P(emptyVote.Signature)
	if err != nil {
		return nil, err
	}

	return &wire.Simplex{
		ChainID: chainID[:],
		EmptyVote: &wire.EmptyVote{
			Metadata:  emptyVoteMetadataToP2P(emptyVote.Vote.EmptyVoteMetadata),
			Signature: sig,
		},
	}, nil
}

func newFinalizeVote(
	chainID ids.ID,
	finalizeVote *common.FinalizeVote,
) (*wire.Simplex, error) {
	sig, err := signatureToP2P(finalizeVote.Signature)
	if err != nil {
		return nil, err
	}

	return &wire.Simplex{
		ChainID: chainID[:],
		FinalizeVote: &wire.Vote{
			BlockHeader: blockHeaderToP2P(finalizeVote.Finalization.BlockHeader),
			Signature:   sig,
		},
	}, nil
}

// signatureToP2P converts a signature to its p2p form.
// It fails if the signer cannot be represented as an avalanchego node ID.
func signatureToP2P(sig common.Signature) (wire.Signature, error) {
	signer, err := sig.Signer.ToAvalancheID()
	if err != nil {
		return wire.Signature{}, fmt.Errorf("%w: %w", errInvalidSigner, err)
	}

	return wire.Signature{
		Signer: signer[:],
		Value:  sig.Value,
	}, nil
}

func newNotarization(
	chainID ids.ID,
	notarization *common.Notarization,
) *wire.Simplex {
	return &wire.Simplex{
		ChainID: chainID[:],
		Notarization: &wire.QuorumCertificate{
			BlockHeader:       blockHeaderToP2P(notarization.Vote.BlockHeader),
			QuorumCertificate: notarization.QC.Bytes(),
		},
	}
}

func newEmptyNotarization(
	chainID ids.ID,
	emptyNotarization *common.EmptyNotarization,
) *wire.Simplex {
	return &wire.Simplex{
		ChainID: chainID[:],
		EmptyNotarization: &wire.EmptyNotarization{
			Metadata:          emptyVoteMetadataToP2P(emptyNotarization.Vote.EmptyVoteMetadata),
			QuorumCertificate: emptyNotarization.QC.Bytes(),
		},
	}
}

func newFinalization(
	chainID ids.ID,
	finalization *common.Finalization,
) *wire.Simplex {
	return &wire.Simplex{
		ChainID: chainID[:],
		Finalization: &wire.QuorumCertificate{
			BlockHeader:       blockHeaderToP2P(finalization.Finalization.BlockHeader),
			QuorumCertificate: finalization.QC.Bytes(),
		},
	}
}

func newReplicationRequest(
	chainID ids.ID,
	replicationRequest *common.ReplicationRequest,
) *wire.Simplex {
	return &wire.Simplex{
		ChainID: chainID[:],
		ReplicationRequest: &wire.ReplicationRequest{
			Seqs:               replicationRequest.Seqs,
			LatestRound:        replicationRequest.LatestRound,
			Rounds:             replicationRequest.Rounds,
			LatestFinalizedSeq: replicationRequest.LatestFinalizedSeq,
		},
	}
}

func newReplicationResponse(
	chainID ids.ID,
	replicationResponse *common.VerifiedReplicationResponse,
) *wire.Simplex {
	data := replicationResponse.Data

	// quorumRoundToP2P returns nil for the genesis finalization, which has no
	// QC and therefore can't be sent. Such rounds are omitted from the response.
	qrs := make([]wire.QuorumRound, 0, len(data))
	for _, qr := range data {
		p2pQR := quorumRoundToP2P(&qr)
		if p2pQR == nil {
			continue
		}
		qrs = append(qrs, *p2pQR)
	}

	return &wire.Simplex{
		ChainID: chainID[:],
		ReplicationResponse: &wire.ReplicationResponse{
			Data:        qrs,
			LatestRound: maybeQuorumRoundToP2P(replicationResponse.LatestRound),
			LatestSeq:   maybeQuorumRoundToP2P(replicationResponse.LatestFinalizedSeq),
		},
	}
}

// maybeQuorumRoundToP2P is like quorumRoundToP2P, but returns nil if [qr] is
// nil.
func maybeQuorumRoundToP2P(qr *common.VerifiedQuorumRound) *wire.QuorumRound {
	if qr == nil {
		return nil
	}
	return quorumRoundToP2P(qr)
}

func newBlockDigestRequest(
	chainID ids.ID,
	blockDigestRequest *common.BlockDigestRequest,
) *wire.Simplex {
	return &wire.Simplex{
		ChainID: chainID[:],
		BlockDigestRequest: &wire.BlockDigestRequest{
			Seq:    blockDigestRequest.Seq,
			Digest: wire.Digest(blockDigestRequest.Digest),
		},
	}
}

func newAuxiliaryInfo(
	chainID ids.ID,
	auxInfo *common.AuxiliaryInfo,
) *wire.Simplex {
	return &wire.Simplex{
		ChainID: chainID[:],
		AuxiliaryInfo: &wire.AuxiliaryInfo{
			Epoch:   auxInfo.Epoch,
			Version: uint32(auxInfo.Version),
			Data:    auxInfo.Data,
		},
	}
}

func newEpochTransitionApproval(
	chainID ids.ID,
	approval *common.ValidatorSetApproval,
) (*wire.Simplex, error) {
	nodeID, err := approval.NodeID.ToAvalancheID()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidSigner, err)
	}

	return &wire.Simplex{
		ChainID: chainID[:],
		EpochTransitionApproval: &wire.ValidatorSetApproval{
			NodeID:        nodeID[:],
			AuxInfoDigest: approval.AuxInfoDigest[:],
			PChainHeight:  approval.PChainHeight,
			Signature:     approval.Signature,
		},
	}, nil
}

func blockHeaderToP2P(bh common.BlockHeader) wire.BlockHeader {
	return wire.BlockHeader{
		ProtocolMetadata: wire.ProtocolMetadata{
			Version: bh.Version,
			Epoch:   bh.Epoch,
			Round:   bh.Round,
			Seq:     bh.Seq,
			Prev:    wire.Digest(bh.Prev),
		},
		Digest: wire.Digest(bh.Digest),
	}
}

func quorumRoundToP2P(qr *common.VerifiedQuorumRound) *wire.QuorumRound {
	p2pQR := &wire.QuorumRound{}

	if qr.VerifiedBlock != nil {
		bytes := qr.VerifiedBlock.Bytes()

		p2pQR.Block = bytes
	}
	if qr.Notarization != nil {
		p2pQR.Notarization = &wire.QuorumCertificate{
			BlockHeader:       blockHeaderToP2P(qr.Notarization.Vote.BlockHeader),
			QuorumCertificate: qr.Notarization.QC.Bytes(),
		}
	}
	if qr.Finalization != nil {
		// This can only happen if the finalization of the genesis block is being sent
		if qr.Finalization.QC == nil {
			return nil
		}
		p2pQR.Finalization = &wire.QuorumCertificate{
			BlockHeader:       blockHeaderToP2P(qr.Finalization.Finalization.BlockHeader),
			QuorumCertificate: qr.Finalization.QC.Bytes(),
		}
	}
	if qr.EmptyNotarization != nil {
		p2pQR.EmptyNotarization = &wire.EmptyNotarization{
			Metadata:          emptyVoteMetadataToP2P(qr.EmptyNotarization.Vote.EmptyVoteMetadata),
			QuorumCertificate: qr.EmptyNotarization.QC.Bytes(),
		}
	}
	return p2pQR
}

func emptyVoteMetadataToP2P(ev common.EmptyVoteMetadata) wire.EmptyVoteMetadata {
	return wire.EmptyVoteMetadata{
		Epoch: ev.Epoch,
		Round: ev.Round,
	}
}
