// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"context"
	"errors"
	"fmt"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/graft/simplex/wire"
	"github.com/ava-labs/avalanchego/ids"
)

var (
	errNilField            = errors.New("nil field")
	errInvalidDigestLength = errors.New("invalid digest length")
	errInvalidSigner       = errors.New("invalid signer")
)

func emptyNotarizationMessageFromP2P(emptyNotarization *wire.EmptyNotarization, qcDeserializer *QCDeserializer) (*common.Message, error) {
	notarization, err := emptyNotarizationFromP2P(emptyNotarization, qcDeserializer)
	if err != nil {
		return nil, fmt.Errorf("failed to convert empty notarization: %w", err)
	}

	return &common.Message{
		EmptyNotarization: notarization,
	}, nil
}

func notarizationMessageFromP2P(notarization *wire.QuorumCertificate, qcDeserializer *QCDeserializer) (*common.Message, error) {
	note, err := notarizationFromP2P(notarization, qcDeserializer)
	if err != nil {
		return nil, fmt.Errorf("failed to convert notarization: %w", err)
	}

	return &common.Message{
		Notarization: note,
	}, nil
}

func finalizationMessageFromP2P(finalization *wire.QuorumCertificate, qcDeserializer *QCDeserializer) (*common.Message, error) {
	finalizationMsg, err := finalizationFromP2P(finalization, qcDeserializer)
	if err != nil {
		return nil, fmt.Errorf("failed to convert finalization: %w", err)
	}

	return &common.Message{
		Finalization: finalizationMsg,
	}, nil
}

func blockProposalFromP2P(ctx context.Context, blockProposal *wire.BlockProposal, deserializer *blockDeserializer) (*common.Message, error) {
	if len(blockProposal.Block) == 0 {
		return nil, errNilField
	}

	block, err := deserializer.DeserializeBlock(ctx, blockProposal.Block)
	if err != nil {
		return nil, fmt.Errorf("failed to deserialize block: %w", err)
	}

	vote, err := p2pVoteToSimplexVote(blockProposal.Vote)
	if err != nil {
		return nil, fmt.Errorf("failed to deserialize vote: %w", err)
	}

	return &common.Message{
		BlockMessage: &common.BlockMessage{
			Block: block,
			Vote:  vote,
		},
	}, nil
}

func voteFromP2P(vote *wire.Vote) (*common.Message, error) {
	simplexVote, err := p2pVoteToSimplexVote(*vote)
	if err != nil {
		return nil, fmt.Errorf("failed to convert p2p vote to simplex vote: %w", err)
	}
	return &common.Message{
		VoteMessage: &simplexVote,
	}, nil
}

func emptyVoteFromP2P(emptyVote *wire.EmptyVote) (*common.Message, error) {
	sig, err := p2pSignatureToSimplexSignature(emptyVote.Signature)
	if err != nil {
		return nil, err
	}

	return &common.Message{
		EmptyVoteMessage: &common.EmptyVote{
			Vote: common.ToBeSignedEmptyVote{
				EmptyVoteMetadata: emptyVoteMetadataFromP2P(emptyVote.Metadata),
			},
			Signature: sig,
		},
	}, nil
}

func finalizeVoteFromP2P(finalizeVote *wire.Vote) (*common.Message, error) {
	sig, err := p2pSignatureToSimplexSignature(finalizeVote.Signature)
	if err != nil {
		return nil, err
	}

	return &common.Message{
		FinalizeVote: &common.FinalizeVote{
			Finalization: common.ToBeSignedFinalization{
				BlockHeader: p2pBlockHeaderToSimplexBlockHeader(finalizeVote.BlockHeader),
			},
			Signature: sig,
		},
	}, nil
}

func replicationRequestFromP2P(replicationRequest *wire.ReplicationRequest) *common.Message {
	return &common.Message{
		ReplicationRequest: &common.ReplicationRequest{
			Seqs:               replicationRequest.Seqs,
			Rounds:             replicationRequest.Rounds,
			LatestRound:        replicationRequest.LatestRound,
			LatestFinalizedSeq: replicationRequest.LatestFinalizedSeq,
		},
	}
}

func replicationResponseFromP2P(ctx context.Context, replicationResponse *wire.ReplicationResponse, blockDeserializer *blockDeserializer, qcDeserializer *QCDeserializer) (*common.Message, error) {
	latestRound, err := maybeQuorumRoundFromP2P(ctx, replicationResponse.LatestRound, blockDeserializer, qcDeserializer)
	if err != nil {
		return nil, fmt.Errorf("failed to convert latest round: %w", err)
	}

	latestSeq, err := maybeQuorumRoundFromP2P(ctx, replicationResponse.LatestSeq, blockDeserializer, qcDeserializer)
	if err != nil {
		return nil, fmt.Errorf("failed to convert latest seq: %w", err)
	}

	data := make([]common.QuorumRound, 0, len(replicationResponse.Data))
	for i := range replicationResponse.Data {
		converted, err := quorumRoundFromP2P(ctx, &replicationResponse.Data[i], blockDeserializer, qcDeserializer)
		if err != nil {
			return nil, err
		}
		data = append(data, *converted)
	}

	return &common.Message{
		ReplicationResponse: &common.ReplicationResponse{
			LatestRound: latestRound,
			LatestSeq:   latestSeq,
			Data:        data,
		},
	}, nil
}

func blockDigestRequestFromP2P(blockDigestRequest *wire.BlockDigestRequest) *common.Message {
	return &common.Message{
		BlockDigestRequest: &common.BlockDigestRequest{
			Seq:    blockDigestRequest.Seq,
			Digest: common.Digest(blockDigestRequest.Digest),
		},
	}
}

func auxiliaryInfoFromP2P(auxInfo *wire.AuxiliaryInfo) *common.Message {
	return &common.Message{
		AuxiliaryInfo: &common.AuxiliaryInfo{
			Epoch:   auxInfo.Epoch,
			Version: common.VersionID(auxInfo.Version),
			Data:    auxInfo.Data,
		},
	}
}

func epochTransitionApprovalFromP2P(approval *wire.ValidatorSetApproval) (*common.Message, error) {
	nodeID, err := ids.ToNodeID(approval.NodeID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidSigner, err)
	}

	auxInfoDigest, err := digestFromP2P(approval.AuxInfoDigest)
	if err != nil {
		return nil, fmt.Errorf("failed to convert aux info digest: %w", err)
	}

	return &common.Message{
		EpochTransitionApproval: &common.ValidatorSetApproval{
			NodeID:        common.NodeIDFromAvalancheID(nodeID),
			AuxInfoDigest: auxInfoDigest,
			PChainHeight:  approval.PChainHeight,
			Signature:     approval.Signature,
		},
	}, nil
}

// HELPERS -----------------
func p2pVoteToSimplexVote(p2pVote wire.Vote) (common.Vote, error) {
	signature, err := p2pSignatureToSimplexSignature(p2pVote.Signature)
	if err != nil {
		return common.Vote{}, err
	}

	v := common.Vote{
		Vote: common.ToBeSignedVote{
			BlockHeader: p2pBlockHeaderToSimplexBlockHeader(p2pVote.BlockHeader),
		},
		Signature: signature,
	}

	return v, nil
}

func p2pSignatureToSimplexSignature(p2pSig wire.Signature) (common.Signature, error) {
	nodeID, err := ids.ToNodeID(p2pSig.Signer)
	if err != nil {
		return common.Signature{}, fmt.Errorf("%w: %w", errInvalidSigner, err)
	}

	return common.Signature{
		Signer: common.NodeIDFromAvalancheID(nodeID),
		Value:  p2pSig.Value,
	}, nil
}

func p2pBlockHeaderToSimplexBlockHeader(p2pHeader wire.BlockHeader) common.BlockHeader {
	md := p2pHeader.ProtocolMetadata
	return common.BlockHeader{
		ProtocolMetadata: common.ProtocolMetadata{
			Version: md.Version,
			Epoch:   md.Epoch,
			Round:   md.Round,
			Seq:     md.Seq,
			Prev:    common.Digest(md.Prev),
		},
		Digest: common.Digest(p2pHeader.Digest),
	}
}

func emptyVoteMetadataFromP2P(emptyVote wire.EmptyVoteMetadata) common.EmptyVoteMetadata {
	return common.EmptyVoteMetadata{
		Round: emptyVote.Round,
		Epoch: emptyVote.Epoch,
	}
}

func digestFromP2P(p2pDigest []byte) (common.Digest, error) {
	if len(p2pDigest) != 32 {
		return common.Digest{}, fmt.Errorf("%w: got %d, expected %d", errInvalidDigestLength, len(p2pDigest), 32)
	}

	var digest common.Digest
	copy(digest[:], p2pDigest)
	return digest, nil
}

func quorumCertificateFromP2P(qcBytes []byte, qcDeserializer *QCDeserializer) (common.QuorumCertificate, error) {
	if qcBytes == nil {
		return nil, errNilField
	}

	simplexQC, err := qcDeserializer.DeserializeQuorumCertificate(qcBytes)
	if err != nil {
		return nil, err
	}

	return simplexQC, nil
}

func notarizationFromP2P(notarization *wire.QuorumCertificate, qcDeserializer *QCDeserializer) (*common.Notarization, error) {
	qc, err := quorumCertificateFromP2P(notarization.QuorumCertificate, qcDeserializer)
	if err != nil {
		return nil, fmt.Errorf("failed to convert quorum certificate: %w", err)
	}

	return &common.Notarization{
		Vote: common.ToBeSignedVote{
			BlockHeader: p2pBlockHeaderToSimplexBlockHeader(notarization.BlockHeader),
		},
		QC: qc,
	}, nil
}

func emptyNotarizationFromP2P(emptyNotarization *wire.EmptyNotarization, qcDeserializer *QCDeserializer) (*common.EmptyNotarization, error) {
	if emptyNotarization == nil {
		return nil, errNilField
	}

	qc, err := quorumCertificateFromP2P(emptyNotarization.QuorumCertificate, qcDeserializer)
	if err != nil {
		return nil, fmt.Errorf("failed to convert quorum certificate: %w", err)
	}

	return &common.EmptyNotarization{
		Vote: common.ToBeSignedEmptyVote{
			EmptyVoteMetadata: emptyVoteMetadataFromP2P(emptyNotarization.Metadata),
		},
		QC: qc,
	}, nil
}

func finalizationFromP2P(finalization *wire.QuorumCertificate, qcDeserializer *QCDeserializer) (*common.Finalization, error) {
	qc, err := quorumCertificateFromP2P(finalization.QuorumCertificate, qcDeserializer)
	if err != nil {
		return nil, fmt.Errorf("failed to convert quorum certificate: %w", err)
	}

	return &common.Finalization{
		Finalization: common.ToBeSignedFinalization{
			BlockHeader: p2pBlockHeaderToSimplexBlockHeader(finalization.BlockHeader),
		},
		QC: qc,
	}, nil
}

// maybeQuorumRoundFromP2P is equivalent to quorumRoundFromP2P, but does not
// error when [qr] is nil.
func maybeQuorumRoundFromP2P(ctx context.Context, qr *wire.QuorumRound, blockDeserializer *blockDeserializer, qcDeserializer *QCDeserializer) (*common.QuorumRound, error) {
	if qr == nil {
		return nil, nil
	}
	return quorumRoundFromP2P(ctx, qr, blockDeserializer, qcDeserializer)
}

func quorumRoundFromP2P(ctx context.Context, qr *wire.QuorumRound, blockDeserializer *blockDeserializer, qcDeserializer *QCDeserializer) (*common.QuorumRound, error) {
	if qr == nil {
		return nil, errNilField
	}

	var block common.Block
	if qr.Block != nil {
		dBlock, err := blockDeserializer.DeserializeBlock(ctx, qr.Block)
		if err != nil {
			return nil, fmt.Errorf("failed to convert block: %w", err)
		}
		block = dBlock
	}

	var emptyNotarization *common.EmptyNotarization
	if qr.EmptyNotarization != nil {
		eNote, err := emptyNotarizationFromP2P(qr.EmptyNotarization, qcDeserializer)
		if err != nil {
			return nil, fmt.Errorf("failed to convert empty notarization: %w", err)
		}
		emptyNotarization = eNote
	}

	var notarization *common.Notarization
	if qr.Notarization != nil {
		note, err := notarizationFromP2P(qr.Notarization, qcDeserializer)
		if err != nil {
			return nil, fmt.Errorf("failed to convert notarization: %w", err)
		}
		notarization = note
	}

	var finalization *common.Finalization
	if qr.Finalization != nil {
		finalize, err := finalizationFromP2P(qr.Finalization, qcDeserializer)
		if err != nil {
			return nil, fmt.Errorf("failed to convert finalization: %w", err)
		}
		finalization = finalize
	}

	return &common.QuorumRound{
		Block:             block,
		EmptyNotarization: emptyNotarization,
		Notarization:      notarization,
		Finalization:      finalization,
	}, nil
}
