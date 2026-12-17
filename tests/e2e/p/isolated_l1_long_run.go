// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package p

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/config"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/tests"
	"github.com/ava-labs/avalanchego/tests/fixture/e2e"
	"github.com/ava-labs/avalanchego/tests/fixture/tmpnet"
	"github.com/ava-labs/avalanchego/utils/crypto/secp256k1"
	"github.com/ava-labs/avalanchego/vms/example/xsvm/api"
)

const (
	// isolatedL1LongRunDurationEnv enables the long-running test. It is the time the L1
	// runs isolated, e.g. "1h".
	isolatedL1LongRunDurationEnv = "ISOLATED_L1_LONG_RUN_DURATION"
	// isolatedL1LongRunRejoinedDurationEnv is the time the L1 runs after it
	// rejoins the P-chain. Defaults to [isolatedL1LongRunDurationEnv].
	isolatedL1LongRunRejoinedDurationEnv = "ISOLATED_L1_LONG_RUN_REJOINED_DURATION"
	// isolatedL1LongRunRestartIntervalEnv is the time between restart events.
	isolatedL1LongRunRestartIntervalEnv = "ISOLATED_L1_LONG_RUN_RESTART_INTERVAL"

	isolatedL1LongRunLabel                  = "isolated-l1-long-run"
	defaultIsolatedL1LongRunRestartInterval = 5 * time.Minute
	isolatedL1LongRunTxInterval             = 5 * time.Second
	// Every [isolatedL1LongRunOutageEvery]th restart event stops every validator
	// at once instead of restarting one of them.
	isolatedL1LongRunOutageEvery = 4
)

var _ = e2e.DescribePChain("[Isolated L1 Long Run]", ginkgo.Label(isolatedL1LongRunLabel), func() {
	tc := e2e.NewTestContext()
	require := require.New(tc)

	ginkgo.It("keeps producing blocks while validators reconnect, before and after rejoining the P-chain", func() {
		durationStr := os.Getenv(isolatedL1LongRunDurationEnv)
		if durationStr == "" {
			ginkgo.Skip(isolatedL1LongRunDurationEnv + " is not set")
		}
		isolatedDuration, err := time.ParseDuration(durationStr)
		require.NoError(err)
		rejoinedDuration := durationFromEnv(tc, isolatedL1LongRunRejoinedDurationEnv, isolatedDuration)
		restartInterval := durationFromEnv(tc, isolatedL1LongRunRestartIntervalEnv, defaultIsolatedL1LongRunRestartInterval)

		var (
			env        = e2e.GetEnv(tc)
			network    = env.GetNetwork()
			keychain   = env.NewKeychain()
			pWallet    = e2e.NewWallet(tc, keychain, env.GetRandomNodeURI()).P()
			chainKey   = e2e.NewPrivateKey(tc)
			validators = []*tmpnet.Node{
				tmpnet.NewEphemeralNode(tmpnet.FlagsMap{}),
				tmpnet.NewEphemeralNode(tmpnet.FlagsMap{}),
				tmpnet.NewEphemeralNode(tmpnet.FlagsMap{}),
			}
		)

		subnetID, chainTx := createSubnetAndChain(tc, pWallet, keychain, chainKey)
		chainID := chainTx.ID()

		tc.By("starting three validators for the isolated L1", func() {
			configFile := writeIsolatedL1ConfigFile(tc, network, chainTx, validators)
			for _, node := range validators {
				node.Flags[config.IsolatedL1ConfigFileKey] = configFile
			}
			startIsolatedFromScratch(tc, network, validators)
			for _, node := range validators {
				// Stops the node at the end of the test.
				tc.DeferCleanup(func() {
					tc.Log().Info("shutting down isolated L1 validator", zap.Stringer("nodeID", node.NodeID))
					ctx, cancel := context.WithTimeout(context.Background(), e2e.DefaultTimeout)
					defer cancel()
					require.NoError(node.Stop(ctx))
				})
				e2e.WaitForHealthy(tc, node)
			}
		})

		firstRecipient := e2e.NewPrivateKey(tc).Address()
		tc.By("producing the first block while isolated", func() {
			issueTransfer(tc, validators[0], chainID, chainKey, firstRecipient)
			for _, node := range validators {
				requireReceivedTransfer(tc, node, chainID, firstRecipient)
			}
		})

		tc.By("running isolated for "+isolatedDuration.String(), func() {
			runWithRestarts(tc, validators, chainID, chainKey, isolatedDuration, restartInterval, func(node *tmpnet.Node) {
				// The other validators' ports may have changed since [node] started.
				setIsolatedBootstrappers(node, validators)
				require.NoError(network.StartNode(tc.DefaultContext(), node))
			}, func() {
				startIsolatedFromScratch(tc, network, validators)
			})
		})

		tc.By("converting the subnet to an L1 with the same validators", func() {
			l1Validators := make([]l1Validator, len(validators))
			for i, node := range validators {
				l1Validators[i] = l1Validator{node: node, weight: isolatedValidatorWeight}
			}
			convertSubnetToL1(tc, pWallet, subnetID, chainID, l1Validators)
		})

		tc.By("rejoining the P-chain", func() {
			restartWithoutIsolatedL1(tc, network, subnetID, validators...)
			for _, node := range validators {
				e2e.WaitForHealthy(tc, node)
			}
		})

		tc.By("running after rejoining for "+rejoinedDuration.String(), func() {
			runWithRestarts(tc, validators, chainID, chainKey, rejoinedDuration, restartInterval, func(node *tmpnet.Node) {
				require.NoError(network.StartNode(tc.DefaultContext(), node))
			}, func() {
				for _, node := range validators {
					require.NoError(network.StartNode(tc.DefaultContext(), node))
				}
			})
		})

		tc.By("a new node syncs the L1's entire history", func() {
			newNode := e2e.AddEphemeralNode(tc, network, tmpnet.NewEphemeralNode(tmpnet.FlagsMap{
				config.TrackSubnetsKey:              subnetID.String(),
				config.PartialSyncPrimaryNetworkKey: "true",
			}))
			e2e.WaitForHealthy(tc, newNode)
			requireReceivedTransfer(tc, newNode, chainID, firstRecipient)

			lastAcceptedID, _, err := api.NewClient(validators[0].GetAccessibleURI(), chainID.String()).LastAccepted(tc.DefaultContext())
			require.NoError(err)
			tc.Eventually(func() bool {
				id, _, err := api.NewClient(newNode.GetAccessibleURI(), chainID.String()).LastAccepted(tc.DefaultContext())
				return err == nil && id == lastAcceptedID
			}, tests.DefaultTimeout, e2e.DefaultPollingInterval, "new node should reach the same last accepted block")
		})
	})
})

// runWithRestarts issues a transfer every [isolatedL1LongRunTxInterval] for [duration],
// rotating the node it is issued through, and requires every validator to
// accept it. Every [restartInterval] it either restarts one validator or, every
// [isolatedL1LongRunOutageEvery]th time, stops every validator and calls
// [restartAll]. [startOne] starts a single stopped validator.
func runWithRestarts(
	tc *e2e.GinkgoTestContext,
	validators []*tmpnet.Node,
	chainID ids.ID,
	chainKey *secp256k1.PrivateKey,
	duration time.Duration,
	restartInterval time.Duration,
	startOne func(node *tmpnet.Node),
	restartAll func(),
) {
	require := require.New(tc)

	var (
		start       = time.Now()
		end         = start.Add(duration)
		nextRestart = start.Add(restartInterval)
		txCount     int
		restarts    int
	)
	for time.Now().Before(end) {
		if !time.Now().Before(nextRestart) {
			restarts++
			if restarts%isolatedL1LongRunOutageEvery == 0 {
				tc.Log().Info("stopping every validator", zap.Int("restartEvent", restarts))
				for _, node := range validators {
					require.NoError(node.Stop(tc.DefaultContext()))
				}
				restartAll()
			} else {
				node := validators[(restarts-1)%len(validators)]
				tc.Log().Info("restarting validator",
					zap.Int("restartEvent", restarts),
					zap.Stringer("nodeID", node.NodeID),
				)
				require.NoError(node.Stop(tc.DefaultContext()))
				startOne(node)
			}
			for _, node := range validators {
				e2e.WaitForHealthy(tc, node)
			}
			nextRestart = time.Now().Add(restartInterval)
		}

		issuer := validators[txCount%len(validators)]
		recipient := e2e.NewPrivateKey(tc).Address()
		issueTransfer(tc, issuer, chainID, chainKey, recipient)
		for _, node := range validators {
			requireReceivedTransfer(tc, node, chainID, recipient)
		}
		txCount++
		if txCount%50 == 0 {
			_, blk, err := api.NewClient(issuer.GetAccessibleURI(), chainID.String()).LastAccepted(tc.DefaultContext())
			require.NoError(err)
			tc.Log().Info("long run progress",
				zap.Int("txs", txCount),
				zap.Uint64("height", blk.Height),
				zap.Int("restartEvents", restarts),
				zap.Duration("elapsed", time.Since(start)),
				zap.Duration("remaining", time.Until(end)),
			)
		}
		time.Sleep(isolatedL1LongRunTxInterval)
	}
	tc.Log().Info("long run finished",
		zap.Int("txs", txCount),
		zap.Int("restartEvents", restarts),
	)
}

// startIsolatedFromScratch starts [nodes], none of which may be running. The
// first node has no bootstrappers and each later node bootstraps from the nodes
// started before it, so neither connects to the P-chain nodes. It does not
// wait for the nodes to be healthy.
func startIsolatedFromScratch(tc *e2e.GinkgoTestContext, network *tmpnet.Network, nodes []*tmpnet.Node) {
	for i, node := range nodes {
		setIsolatedBootstrappers(node, nodes[:i])
		require.NoError(tc, network.StartNode(tc.DefaultContext(), node))
	}
}

// setIsolatedBootstrappers sets the bootstrappers of [node] to the current
// staking addresses of the other nodes in [peers]. Ports are dynamic, so the
// addresses must be read again after a peer restarts.
func setIsolatedBootstrappers(node *tmpnet.Node, peers []*tmpnet.Node) {
	var ips, nodeIDs []string
	for _, peer := range peers {
		if peer == node {
			continue
		}
		ips = append(ips, peer.StakingAddress.String())
		nodeIDs = append(nodeIDs, peer.NodeID.String())
	}
	node.Flags[config.BootstrapIPsKey] = strings.Join(ips, ",")
	node.Flags[config.BootstrapIDsKey] = strings.Join(nodeIDs, ",")
}

func durationFromEnv(tc *e2e.GinkgoTestContext, key string, defaultValue time.Duration) time.Duration {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue
	}
	d, err := time.ParseDuration(value)
	require.NoError(tc, err, "invalid %s", key)
	return d
}
