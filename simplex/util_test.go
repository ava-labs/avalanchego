// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/database/memdb"
	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/graft/simplex/common"
	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/message"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman/snowmantest"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block/blocktest"
	"github.com/ava-labs/avalanchego/snow/networking/sender/sendertest"
	"github.com/ava-labs/avalanchego/snow/validators"
	"github.com/ava-labs/avalanchego/snow/validators/validatorstest"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
	"github.com/ava-labs/avalanchego/utils/crypto/bls/signer/localsigner"
	"github.com/ava-labs/avalanchego/utils/logging"
)

var (
	cachedBLSKey       *localsigner.LocalSigner
	cachedCompressedPK []byte
)

type keyReuseOption bool

const (
	noKeyReuse keyReuseOption = false
	reuseKeys  keyReuseOption = true
)

func init() {
	var err error
	cachedBLSKey, err = localsigner.New()
	if err != nil {
		panic("failed to generate cached BLS key: " + err.Error())
	}
	cachedCompressedPK = cachedBLSKey.PublicKey().Compress()
}

type testNodeConfig struct {
	reuseKeys keyReuseOption
}

type testNodeConfigOption func(*testNodeConfig)

func testNodeConfigWithKeyReuse(cfg *testNodeConfig) {
	cfg.reuseKeys = reuseKeys
}

type newBlockConfig struct {
	// If prev is nil, newBlock will create the genesis block
	prev *Block
}

func newStateMachineBlock(prev *metadata.StateMachineBlock) metadata.StateMachineBlock {
	if prev == nil {
		// Genesis
		return metadata.StateMachineBlock{
			InnerBlock: newTestBlock(newBlockConfig{}),
		}
	}

	prevBH := prev.Metadata.SimplexProtocolMetadata
	prevDigest := prev.Digest()

	return metadata.StateMachineBlock{
		InnerBlock: newTestBlock(newBlockConfig{prev: prev.InnerBlock.(*Block)}),
		Metadata: metadata.StateMachineMetadata{
			SimplexProtocolMetadata: common.ProtocolMetadata{
				Prev:  prevDigest,
				Round: prevBH.Round + 1,
				Seq:   prevBH.Seq + 1,
			},
		},
	}
}

// metadataToBH returns the BlockHeader of a block with the given [md] and [digest].
func metadataToBH(md metadata.StateMachineMetadata, digest common.Digest) common.BlockHeader {
	return common.BlockHeader{
		ProtocolMetadata: md.SimplexProtocolMetadata,
		Digest:           digest,
	}
}

func newTestBlock(config newBlockConfig) *Block {
	// The genesis block
	if config.prev == nil {
		vm := newTestVM()
		innerBlock := &wrappedBlock{
			Block: snowmantest.Genesis,
			vm:    vm,
		}
		bt := newBlockTracker(vm)
		return newBlock(innerBlock, bt)
	}

	vmBlock := snowmantest.BuildChild(config.prev.Block.(*wrappedBlock).Block)
	inner := &wrappedBlock{
		Block: vmBlock,
		vm:    config.prev.Block.(*wrappedBlock).vm,
	}

	return newBlock(inner, config.prev.blockTracker)
}

func newEngineConfig(t *testing.T, numNodes uint64) *Config {
	return newNetworkConfigs(t, numNodes)[0]
}

type testNode struct {
	metadata.NodePKMappings
}

// newConfigsForQC builds a minimal set of configs sufficient for building a QC
// (signers + validator membership). It avoids the heavier per-config setup
// (mocks, WAL, message creator) so it can be called from f.Fuzz outer scope.
func newConfigsForQC(t testing.TB) []*Config {
	numNodes := 4
	require.Positive(t, numNodes)

	chainID := ids.GenerateTestID()
	testNodes := generateTestNodes(t, uint64(numNodes), testNodeConfigWithKeyReuse)
	chainParameters := newSimplexChainParams(testNodes)

	configs := make([]*Config, 0, numNodes)
	for _, node := range testNodes {
		nodeID, err := node.NodeID.ToNodeID().ToAvalancheID()
		require.NoError(t, err)

		configs = append(configs, &Config{
			Ctx: SimplexChainContext{
				NodeID:    nodeID,
				ChainID:   chainID,
				NetworkID: constants.UnitTestID,
			},
			Params: chainParameters,
		})
	}
	return configs
}

// newNetworkConfigs creates a slice of Configs for testing purposes,
// initialized with a common chainID and a set of validators each having
// a freshly generated BLS key.
func newNetworkConfigs(t *testing.T, numNodes uint64) []*Config {
	return newNetworkConfigsWithKeyReuse(t, numNodes, noKeyReuse)
}

// newNetworkConfigsWithKeyReuse is like newNetworkConfigs but allows the
// caller to opt into reusing a single cached BLS key across all validators
// (intended for fuzz tests where BLS key generation dominates setup cost).
func newNetworkConfigsWithKeyReuse(t *testing.T, numNodes uint64, reuseKeys keyReuseOption) []*Config {
	require.Positive(t, numNodes)

	chainID := ids.GenerateTestID()

	testNodes := generateTestNodes(t, numNodes, func(cfg *testNodeConfig) {
		cfg.reuseKeys = reuseKeys
	})
	chainParameters := newSimplexChainParams(testNodes)
	state := newTestValidatorState(t, testNodes)
	configs := make([]*Config, 0, numNodes)

	for _, node := range testNodes {
		sender := &sendertest.External{}
		mc, err := message.NewCreator(
			prometheus.NewRegistry(),
			constants.DefaultNetworkCompressionType,
			10*time.Second,
		)
		require.NoError(t, err)

		nodeID, err := node.NodeID.ToNodeID().ToAvalancheID()
		require.NoError(t, err)

		config := &Config{
			Ctx: SimplexChainContext{
				NodeID:    nodeID,
				ChainID:   chainID,
				NetworkID: constants.UnitTestID,
			},
			Log:                  logging.NoLog{},
			Sender:               sender,
			OutboundMsgBuilder:   mc,
			VM:                   newTestVM(),
			DB:                   memdb.New(),
			WalDirectory:         t.TempDir(),
			Params:               chainParameters,
			State:                state,
			PChainProgressWaiter: noopProgressWaiter{},
		}
		configs = append(configs, config)
	}

	return configs
}

// newTestValidatorState returns a validator state at P-chain height 0 whose
// validator set is [nodes] at every height.
func newTestValidatorState(t *testing.T, nodes metadata.NodePKMappings) *validatorstest.State {
	vdrs := make(map[ids.NodeID]*validators.GetValidatorOutput, len(nodes))
	for _, node := range nodes {
		nodeID, err := node.NodeID.ToNodeID().ToAvalancheID()
		require.NoError(t, err)
		pk, err := bls.PublicKeyFromCompressedBytes(node.PubKey)
		require.NoError(t, err)
		vdrs[nodeID] = &validators.GetValidatorOutput{
			NodeID:    nodeID,
			PublicKey: pk,
			Weight:    node.Weight,
		}
	}

	return &validatorstest.State{
		T: t,
		GetMinimumHeightF: func(context.Context) (uint64, error) {
			return 0, nil
		},
		GetCurrentHeightF: func(context.Context) (uint64, error) {
			return 0, nil
		},
		GetValidatorSetF: func(context.Context, uint64, ids.ID) (map[ids.NodeID]*validators.GetValidatorOutput, error) {
			return vdrs, nil
		},
	}
}

// noopProgressWaiter returns as soon as the context is cancelled, since the
// test P-chain never makes progress.
type noopProgressWaiter struct{}

func (noopProgressWaiter) WaitForProgress(ctx context.Context, _ uint64) error {
	<-ctx.Done()
	return ctx.Err()
}

// newSimplexChainParams creates simplex chain parameters with [nodes] as the initial validators.
func newSimplexChainParams(nodes metadata.NodePKMappings) simplex.ParameterConfig {
	return simplex.ParameterConfig{
		InitialValidators: nodes,
		MaxNetworkDelay:   1 * time.Second,
	}
}

func generateTestNodes(t testing.TB, num uint64, opts ...testNodeConfigOption) metadata.NodePKMappings {
	var cfg testNodeConfig
	for _, opt := range opts {
		opt(&cfg)
	}

	nodes := make(metadata.NodePKMappings, num)
	for i := range nodes {
		var pk []byte
		if cfg.reuseKeys {
			require.NotNil(t, cachedBLSKey, "cached BLS key is not available")
			pk = cachedCompressedPK
		} else {
			ls, err := localsigner.New()
			require.NoError(t, err)
			pk = ls.PublicKey().Compress()
		}

		nodes[i] = metadata.NodePKMapping{
			NodeID: metadata.NewEncodedNodeID(common.NodeIDFromAvalancheID(ids.GenerateTestNodeID())),
			PubKey: pk,
			Weight: 1,
		}
	}
	return nodes
}

// newTestFinalization creates a new finalization over the BlockHeader, by collecting a
// quorum of signatures from the provided configs.
func newTestFinalization(t *testing.T, configs []*Config, bh common.BlockHeader) common.Finalization {
	quorum := common.Quorum(len(configs))
	finalizedVotes := make([]*common.FinalizeVote, 0, quorum)
	crypto := &tmpCryptoOps{}
	nodes := configs[0].Params.InitialValidators.Nodes()

	for _, config := range configs[:quorum] {
		vote := common.ToBeSignedFinalization{
			BlockHeader: bh,
		}
		sig, err := vote.Sign(crypto)
		require.NoError(t, err)
		finalizedVotes = append(finalizedVotes, &common.FinalizeVote{
			Finalization: vote,
			Signature: common.Signature{
				Signer: common.NodeIDFromAvalancheID(config.Ctx.NodeID),
				Value:  sig,
			},
		})
	}

	finalization, err := common.NewFinalization(crypto.CreateSignatureAggregator(nodes), finalizedVotes)
	require.NoError(t, err)
	return finalization
}

func newTestVM() *wrappedVM {
	return &wrappedVM{
		VM: &blocktest.VM{},
		blocks: map[ids.ID]*snowmantest.Block{
			snowmantest.Genesis.ID(): snowmantest.Genesis,
		},
	}
}

// wrappedBlock wraps a test block in a VM so that on Accept, it is stored in the VM's block store.
type wrappedBlock struct {
	*snowmantest.Block
	vm *wrappedVM
}

type wrappedVM struct {
	*blocktest.VM
	blocks map[ids.ID]*snowmantest.Block
}

func (wb *wrappedBlock) Accept(ctx context.Context) error {
	if err := wb.Block.Accept(ctx); err != nil {
		return err
	}

	wb.vm.blocks[wb.ID()] = wb.Block
	return nil
}

func (v *wrappedVM) GetBlockIDAtHeight(_ context.Context, height uint64) (ids.ID, error) {
	for _, block := range v.blocks {
		if block.Height() == height {
			return block.ID(), nil
		}
	}
	return ids.Empty, database.ErrNotFound
}

func (v *wrappedVM) GetBlock(_ context.Context, id ids.ID) (snowman.Block, error) {
	block, exists := v.blocks[id]
	if !exists {
		return nil, database.ErrNotFound
	}
	return block, nil
}

func (v *wrappedVM) LastAccepted(_ context.Context) (ids.ID, error) {
	// find the block with the highest height
	if len(v.blocks) == 0 {
		return ids.Empty, database.ErrNotFound
	}

	lastAccepted := snowmantest.Genesis
	for _, block := range v.blocks {
		if block.Height() > lastAccepted.Height() {
			lastAccepted = block
		}
	}

	return lastAccepted.ID(), nil
}
