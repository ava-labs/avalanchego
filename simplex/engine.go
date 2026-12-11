// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/proto/pb/p2p"
	"github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/version"
	"github.com/ava-labs/avalanchego/vms/proposervm/acp181"
	"github.com/ava-labs/avalanchego/vms/proposervm/block"

	simplexcommon "github.com/ava-labs/avalanchego/graft/simplex/common"
	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
)

var _ common.Engine = (*Engine)(nil)

var (
	errUnknownMessageType   = errors.New("unknown message type")
	errNilSimplexParameters = errors.New("simplex parameters cannot be nil")
)

type Engine struct {
	// list of NoOpsHandler for messages dropped by engine
	common.AllGetsServer
	common.StateSummaryFrontierHandler
	common.AcceptedStateSummaryHandler
	common.AcceptedFrontierHandler
	common.AcceptedHandler
	common.AncestorsHandler
	common.PutHandler
	common.QueryHandler
	common.ChitsHandler

	// Handler that passes application messages to the VM
	common.AppHandler
	vm *vm

	instance *simplex.Instance
	comm     *comm
	crypto   simplex.CryptoOps
	logger   logging.Logger

	shutdown     chan struct{}
	shutdownOnce sync.Once
}

// NewEngine creates a new simplex engine. The VM must be initialized before
// calling this function.
func NewEngine(ctx context.Context, config *Config) (*Engine, error) {
	return newEngineWithSignerVerifier(ctx, config)
}

func newEngineWithSignerVerifier(ctx context.Context, config *Config) (*Engine, error) {
	comm := NewComm(config.Log, config.Ctx, config.Sender, config.OutboundMsgBuilder)
	vm := newVM(config.Log, config.VM)

	genesisBlock, err := getGenesisBlock(ctx, config, vm.blockTracker)
	if err != nil {
		return nil, fmt.Errorf("Could not retrieve genesis block %w", err)
	}

	// TODO: actually get latest block
	vm.blockTracker.init(genesisBlock)

	crypto := &tmpCryptoOps{}
	storage, err := newStorage(ctx, config, crypto, vm.blockTracker)
	if err != nil {
		return nil, err
	}

	wals, err := getWALs(config.WalDirectory)
	if err != nil {
		return nil, err
	}

	instanceConfig := simplex.Config{
		ID: simplexcommon.NodeIDFromAvalancheID(config.Ctx.NodeID),

		LastNonSimplexInnerBlock: genesisBlock,
		ParameterConfig:          config.Params,
		PlatformChain:            newPlatformChain(config.Ctx.SubnetID, config.State, config.Params.InitialValidators, config.PChainProgressWaiter),

		Broadcaster: comm,
		Sender:      comm,

		CryptoOps:  crypto,
		WalCreator: newWALCreator(config.WalDirectory),

		Storage:        storage,
		Logger:         config.Log,
		WALs:           wals,
		VM:             vm,
		ICMETransition: newICMEpochTransition(config.UpgradeConfig),
	}

	return &Engine{
		AllGetsServer:               common.NewNoOpAllGetsServer(config.Log),
		StateSummaryFrontierHandler: common.NewNoOpStateSummaryFrontierHandler(config.Log),
		AcceptedStateSummaryHandler: common.NewNoOpAcceptedStateSummaryHandler(config.Log),
		AcceptedFrontierHandler:     common.NewNoOpAcceptedFrontierHandler(config.Log),
		AcceptedHandler:             common.NewNoOpAcceptedHandler(config.Log),
		AncestorsHandler:            common.NewNoOpAncestorsHandler(config.Log),
		PutHandler:                  common.NewNoOpPutHandler(config.Log),
		QueryHandler:                common.NewNoOpQueryHandler(config.Log),
		ChitsHandler:                common.NewNoOpChitsHandler(config.Log),
		AppHandler:                  config.VM,
		vm:                          vm,

		instance: simplex.NewInstance(instanceConfig),
		comm:     comm,
		crypto:   crypto,
		logger:   config.Log,

		shutdown: make(chan struct{}, 1),
	}, nil
}

// Connected marks [nodeID] as connected, so that [comm] sends messages to it,
// and notifies the VM.
func (e *Engine) Connected(ctx context.Context, nodeID ids.NodeID, nodeVersion *version.Application) error {
	e.comm.connected(nodeID)
	return e.vm.vm.Connected(ctx, nodeID, nodeVersion)
}

// Disconnected marks [nodeID] as disconnected, so that [comm] stops sending
// messages to it, and notifies the VM.
func (e *Engine) Disconnected(ctx context.Context, nodeID ids.NodeID) error {
	e.comm.disconnected(nodeID)
	return e.vm.vm.Disconnected(ctx, nodeID)
}

func (e *Engine) Start(ctx context.Context, _ uint32) error {
	return e.instance.Start(ctx)
}

func (e *Engine) Simplex(ctx context.Context, nodeID ids.NodeID, msg *p2p.Simplex) error {
	simplexMsg, err := e.p2pToSimplexMessage(ctx, msg)
	if err != nil {
		e.logger.Debug("failed to convert p2p message to simplex message", zap.Error(err))
		return nil
	}

	return e.instance.HandleMessage(simplexMsg, simplexcommon.NodeIDFromAvalancheID(nodeID))
}

func (e *Engine) p2pToSimplexMessage(ctx context.Context, msg *p2p.Simplex) (*simplexcommon.Message, error) {
	if msg == nil {
		return nil, errNilField
	}

	switch {
	case msg.GetBlockProposal() != nil:
		return blockProposalFromP2P(ctx, msg.GetBlockProposal(), e.instance)
	case msg.GetEmptyNotarization() != nil:
		return emptyNotarizationMessageFromP2P(msg.GetEmptyNotarization(), e.crypto)
	case msg.GetVote() != nil:
		return voteFromP2P(msg.GetVote())
	case msg.GetEmptyVote() != nil:
		return emptyVoteFromP2P(msg.GetEmptyVote())
	case msg.GetNotarization() != nil:
		return notarizationMessageFromP2P(msg.GetNotarization(), e.crypto)
	case msg.GetFinalizeVote() != nil:
		return finalizeVoteFromP2P(msg.GetFinalizeVote())
	case msg.GetFinalization() != nil:
		return finalizationMessageFromP2P(msg.GetFinalization(), e.crypto)
	case msg.GetReplicationRequest() != nil:
		return replicationRequestFromP2P(msg.GetReplicationRequest()), nil
	case msg.GetReplicationResponse() != nil:
		return replicationResponseFromP2P(ctx, msg.GetReplicationResponse(), e.instance, e.crypto)
	case msg.GetBlockDigestRequest() != nil:
		return blockDigestRequestFromP2P(msg.GetBlockDigestRequest())
	case msg.GetAuxiliaryInfo() != nil:
		return auxiliaryInfoFromP2P(msg.GetAuxiliaryInfo()), nil
	case msg.GetEpochTransitionApproval() != nil:
		return epochTransitionApprovalFromP2P(msg.GetEpochTransitionApproval())
	default:
		return nil, errUnknownMessageType
	}
}

// Gossip is a no-op because there is no need for the Simplex engine
// to periodically pull/push messages from the network.
// This is all handled internally inside of Simplex consensus.
func (*Engine) Gossip(_ context.Context) error {
	return nil
}

// Notify is a no-op because the Simplex engine does not need to be notified of any events from the VM.
// This is because the Simplex instance listens to the VM events by directly calling `WaitForEvent` when needed.
func (*Engine) Notify(_ context.Context, _ common.Message) error {
	return nil
}

func (e *Engine) HealthCheck(ctx context.Context) (interface{}, error) {
	vmIntf, vmErr := e.vm.vm.HealthCheck(ctx)
	intf := map[string]interface{}{
		"consensus": struct{}{},
		"vm":        vmIntf,
	}

	return intf, vmErr
}

func (e *Engine) Shutdown(_ context.Context) error {
	e.shutdownOnce.Do(func() {
		e.instance.Stop()
		e.logger.Info("Stopped simplex instance")
		close(e.shutdown)
	})
	return nil
}

func newICMEpochTransition(upgrades upgrade.Config) metadata.ICMEpochTransition {
	return func(input metadata.ICMEpochInput) metadata.ICMEpochInfo {
		epoch := acp181.NewEpoch(
			upgrades,
			input.ParentPChainHeight,
			block.Epoch{
				PChainHeight: input.ParentEpoch.PChainEpochHeight,
				Number:       input.ParentEpoch.EpochNumber,
				StartTime:    int64(input.ParentEpoch.EpochStartTime),
			},
			input.ParentTimestamp,
			input.ChildTimestamp,
		)
		return metadata.ICMEpochInfo{
			PChainEpochHeight: epoch.PChainHeight,
			EpochNumber:       epoch.Number,
			EpochStartTime:    uint64(epoch.StartTime),
		}
	}
}
