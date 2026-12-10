// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package e2e

import (
	"context"
	"fmt"
	"math/big"
	"os"
	"strings"
	"time"

	"github.com/ava-labs/libevm/accounts/abi/bind"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/ethclient"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/config"
	"github.com/ava-labs/avalanchego/tests"
	"github.com/ava-labs/avalanchego/tests/fixture/tmpnet"
	"github.com/ava-labs/avalanchego/utils/crypto/secp256k1"
	"github.com/ava-labs/avalanchego/vms/avm"
	"github.com/ava-labs/avalanchego/vms/components/gas"
	"github.com/ava-labs/avalanchego/vms/platformvm"
	"github.com/ava-labs/avalanchego/vms/platformvm/txs/fee"
	"github.com/ava-labs/avalanchego/vms/secp256k1fx"
	"github.com/ava-labs/avalanchego/wallet/chain/p/builder"
	"github.com/ava-labs/avalanchego/wallet/subnet/primary"
	"github.com/ava-labs/avalanchego/wallet/subnet/primary/common"

	ethcommon "github.com/ava-labs/libevm/common"
)

const (
	DefaultTimeout = tests.DefaultTimeout

	DefaultPollingInterval = tmpnet.DefaultPollingInterval

	// Setting this env will disable post-test bootstrap
	// checks. Useful for speeding up iteration during test
	// development.
	SkipBootstrapChecksEnvName = "E2E_SKIP_BOOTSTRAP_CHECKS"

	DefaultValidatorStartTimeDiff = tmpnet.DefaultValidatorStartTimeDiff

	DefaultGasLimit = uint64(21000) // Standard gas limit

	// Directory used to store private networks (specific to a single test)
	// under the shared network dir.
	PrivateNetworksDirName = "private_networks"
)

// NewPrivateKey returns a new private key.
func NewPrivateKey(tc tests.TestContext) *secp256k1.PrivateKey {
	key, err := secp256k1.NewPrivateKey()
	require.NoError(tc, err)
	return key
}

// Create a new wallet for the provided keychain against the specified node URI.
func NewWallet(tc tests.TestContext, keychain *secp256k1fx.Keychain, nodeURI tmpnet.NodeURI) *primary.Wallet {
	return NewWalletWithConfig(tc, keychain, nodeURI, primary.WalletConfig{})
}

func NewWalletWithConfig(
	tc tests.TestContext,
	keychain *secp256k1fx.Keychain,
	nodeURI tmpnet.NodeURI,
	config primary.WalletConfig,
) *primary.Wallet {
	log := tc.Log()
	log.Info("initializing a new wallet",
		zap.Stringer("nodeID", nodeURI.NodeID),
		zap.String("URI", nodeURI.URI),
	)

	// Specs in one process share a pre-funded key. A node that lags could give
	// the wallet UTXOs that an earlier spec spent through another node.
	//
	// Antithesis has no e2e environment, so it skips this wait. That is safe
	// only while Antithesis makes one wallet per key.
	if te := GetEnv(tc); te != nil {
		waitForHeights(tc, nodeURI.URI, te.GetNetwork().GetNodeURIs())
	}

	baseWallet, err := primary.MakeWallet(
		tc.DefaultContext(),
		nodeURI.URI,
		keychain,
		keychain,
		config,
	)
	require.NoError(tc, err)
	wallet := primary.NewWalletWithOptions(
		baseWallet,
		common.WithIssuanceHandler(func(r common.IssuanceReceipt) {
			log.Info("issued transaction",
				zap.String("chainAlias", r.ChainAlias),
				zap.Stringer("txID", r.TxID),
				zap.Duration("duration", r.Duration),
			)
		}),
		common.WithConfirmationHandler(func(r common.ConfirmationReceipt) {
			log.Info("confirmed transaction",
				zap.String("chainAlias", r.ChainAlias),
				zap.Stringer("txID", r.TxID),
				zap.Duration("totalDuration", r.TotalDuration),
				zap.Duration("confirmationDuration", r.ConfirmationDuration),
			)
		}),
		// Reducing the default from 100ms speeds up detection of tx acceptance
		common.WithPollFrequency(10*time.Millisecond),
	)
	OutputWalletBalances(tc, wallet)
	return wallet
}

// heights holds the chain heights of one node.
type heights struct {
	// p is the P-Chain last accepted height
	p uint64
	// x is the X-Chain last accepted height
	x uint64
	// c is the C-Chain last executed height, not the last accepted height.
	c uint64
}

// waitForHeights waits until the node at uri reaches the highest heights of
// nodes.
func waitForHeights(tc tests.TestContext, uri string, nodes []tmpnet.NodeURI) {
	ctx := tc.DefaultContext()
	var want heights
	for _, node := range nodes {
		h, err := getHeights(ctx, node.URI)
		require.NoError(tc, err)
		want = heights{
			p: max(want.p, h.p),
			x: max(want.x, h.x),
			c: max(want.c, h.c),
		}
	}

	tc.Eventually(
		func() bool {
			got, err := getHeights(ctx, uri)
			require.NoError(tc, err)
			return got.p >= want.p && got.x >= want.x && got.c >= want.c
		},
		DefaultTimeout,
		// Poll faster than DefaultPollingInterval, because this wait runs
		// every time a spec makes a wallet.
		10*time.Millisecond,
		fmt.Sprintf("node at %s did not reach heights %+v", uri, want),
	)
}

// getHeights fetches the heights of the node at uri.
func getHeights(ctx context.Context, uri string) (heights, error) {
	p, err := platformvm.NewClient(uri).GetHeight(ctx)
	if err != nil {
		return heights{}, fmt.Errorf("getting P-Chain height: %w", err)
	}

	x, err := avm.NewClient(uri, "X").GetHeight(ctx)
	if err != nil {
		return heights{}, fmt.Errorf("getting X-Chain height: %w", err)
	}

	ethClient, err := ethclient.DialContext(ctx, uri+"/ext/bc/C/rpc")
	if err != nil {
		return heights{}, fmt.Errorf("dialing C-Chain: %w", err)
	}
	defer ethClient.Close()

	c, err := ethClient.BlockNumber(ctx)
	if err != nil {
		return heights{}, fmt.Errorf("getting C-Chain height: %w", err)
	}

	return heights{p: p, x: x, c: c}, nil
}

// OutputWalletBalances outputs the X-Chain and P-Chain balances of the provided wallet.
func OutputWalletBalances(tc tests.TestContext, wallet *primary.Wallet) {
	_, _ = GetWalletBalances(tc, wallet)
}

// GetWalletBalances retrieves the X-Chain and P-Chain balances of the provided wallet.
func GetWalletBalances(tc tests.TestContext, wallet *primary.Wallet) (uint64, uint64) {
	require := require.New(tc)
	var (
		xWallet  = wallet.X()
		xBuilder = xWallet.Builder()
		pWallet  = wallet.P()
		pBuilder = pWallet.Builder()
	)
	xBalances, err := xBuilder.GetFTBalance()
	require.NoError(err, "failed to fetch X-chain balances")
	pBalances, err := pBuilder.GetBalance()
	require.NoError(err, "failed to fetch P-chain balances")
	var (
		xContext    = xBuilder.Context()
		avaxAssetID = xContext.AVAXAssetID
		xAVAX       = xBalances[avaxAssetID]
		pAVAX       = pBalances[avaxAssetID]
	)
	tc.Log().Info("wallet balances in nAVAX",
		zap.Uint64("xChain", xAVAX),
		zap.Uint64("pChain", pAVAX),
	)
	return xAVAX, pAVAX
}

// Create a new eth client targeting the specified node URI.
func NewEthClient(tc tests.TestContext, nodeURI tmpnet.NodeURI) *ethclient.Client {
	tc.Log().Info("initializing a new eth client",
		zap.Stringer("nodeID", nodeURI.NodeID),
		zap.String("URI", nodeURI.URI),
	)
	nodeAddress := strings.Split(nodeURI.URI, "//")[1]
	uri := fmt.Sprintf("http://%s/ext/bc/C/rpc", nodeAddress)
	client, err := ethclient.Dial(uri)
	require.NoError(tc, err)
	return client
}

// Adds an ephemeral node intended to be used by a single test.
func AddEphemeralNode(tc tests.TestContext, network *tmpnet.Network, node *tmpnet.Node) *tmpnet.Node {
	require := require.New(tc)

	require.NoError(network.StartNode(tc.DefaultContext(), node))

	tc.DeferCleanup(func() {
		tc.Log().Info("shutting down ephemeral node",
			zap.Stringer("nodeID", node.NodeID),
		)
		ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout)
		defer cancel()
		require.NoError(node.Stop(ctx))
	})
	return node
}

// Wait for the given node to report healthy.
func WaitForHealthy(t require.TestingT, node *tmpnet.Node) {
	// Need to use explicit context (vs DefaultContext()) to support use with DeferCleanup
	ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout)
	defer cancel()
	require.NoError(t, node.WaitForHealthy(ctx))
}

// Sends an eth transaction and waits for the transaction receipt from the
// execution of the transaction.
func SendEthTransaction(tc tests.TestContext, ethClient *ethclient.Client, signedTx *types.Transaction) *types.Receipt {
	require := require.New(tc)

	txID := signedTx.Hash()
	tc.Log().Info("sending eth transaction",
		zap.Stringer("txID", txID),
	)

	require.NoError(ethClient.SendTransaction(tc.DefaultContext(), signedTx))

	receipt, err := AwaitEthReceipt(tc.DefaultContext(), ethClient, signedTx)
	require.NoError(err, "AwaitEthReceipt()")

	tc.Log().Info("eth transaction accepted",
		zap.Stringer("txID", txID),
		zap.Uint64("gasUsed", receipt.GasUsed),
		zap.Stringer("gasPrice", receipt.EffectiveGasPrice),
		zap.Stringer("blockNumber", receipt.BlockNumber),
	)
	return receipt
}

// AwaitEthReceipt returns the receipt of the transaction once its block has
// been executed.
func AwaitEthReceipt(ctx context.Context, c *ethclient.Client, tx *types.Transaction) (*types.Receipt, error) {
	receipt, err := bind.WaitMined(ctx, c, tx)
	if err != nil {
		return nil, err
	}
	// SAE serves state at a height only once it has executed.
	_, err = c.NonceAt(ctx, ethcommon.Address{}, receipt.BlockNumber)
	return receipt, err
}

// Determines the suggested gas price for the configured client that will
// maximize the chances of transaction acceptance.
func SuggestGasPrice(tc tests.TestContext, ethClient *ethclient.Client) *big.Int {
	gasPrice, err := ethClient.SuggestGasPrice(tc.DefaultContext())
	require.NoError(tc, err)

	tc.Log().Info("suggested gas price",
		zap.Stringer("price", gasPrice),
	)

	// Double the suggested gas price to maximize the chances of
	// acceptance. Maybe this can be revisited pending resolution of
	// https://github.com/ava-labs/coreth/issues/314.
	gasPrice.Add(gasPrice, gasPrice)
	return gasPrice
}

// Helper simplifying use via an option of a gas price appropriate for testing.
func WithSuggestedGasPrice(tc tests.TestContext, ethClient *ethclient.Client) common.Option {
	baseFee := SuggestGasPrice(tc, ethClient)
	require.Truef(tc, baseFee.IsUint64(), "suggested gas price %s overflows uint64", baseFee)
	return common.WithBaseFee(gas.Price(baseFee.Uint64()))
}

// CheckBootstrapIsPossible verifies that a new node can bootstrap into the
// network. If the check runs, it returns the new node.
func CheckBootstrapIsPossible(tc tests.TestContext, network *tmpnet.Network) *tmpnet.Node {
	require := require.New(tc)

	if len(os.Getenv(SkipBootstrapChecksEnvName)) > 0 {
		tc.Log().Info("skipping bootstrap check due to env var being set",
			zap.String("envVar", SkipBootstrapChecksEnvName),
		)
		return nil
	}
	tc.By("checking if bootstrap is possible with the current network state")

	// Ensure all subnets are bootstrapped
	subnetIDs := make([]string, len(network.Subnets))
	for i, subnet := range network.Subnets {
		subnetIDs[i] = subnet.SubnetID.String()
	}
	flags := tmpnet.FlagsMap{
		config.TrackSubnetsKey: strings.Join(subnetIDs, ","),
	}

	node := tmpnet.NewEphemeralNode(flags)
	require.NoError(network.StartNode(tc.DefaultContext(), node))
	// StartNode will initiate node stop if an error is encountered during start,
	// so no further cleanup effort is required if an error is seen here.

	// Register a cleanup to ensure the node is stopped at the end of the test
	tc.DeferCleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout)
		defer cancel()
		require.NoError(node.Stop(ctx))
	})

	// Check that the node becomes healthy within timeout
	require.NoError(node.WaitForHealthy(tc.DefaultContext()))

	// Ensure that the primary validators are still healthy
	for _, node := range network.Nodes {
		if node.IsEphemeral {
			continue
		}
		healthy, err := node.IsHealthy(tc.DefaultContext())
		require.NoError(err)
		require.True(healthy, "primary validator %s is not healthy", node.NodeID)
	}

	return node
}

// Start a temporary network with the provided avalanchego binary.
func StartNetwork(
	tc tests.TestContext,
	network *tmpnet.Network,
	rootNetworkDir string,
	shutdownDelay time.Duration,
	networkCmd NetworkCmd,
) {
	require := require.New(tc)

	nodeCount := len(network.Nodes)
	timeout, err := network.DefaultRuntimeConfig.GetNetworkStartTimeout(nodeCount)
	require.NoError(err)
	tc.Log().Info("waiting for network to start",
		zap.Float64("timeoutSeconds", timeout.Seconds()),
	)
	ctx := tc.ContextWithTimeout(timeout)

	err = tmpnet.BootstrapNewNetwork(
		ctx,
		tc.Log(),
		network,
		rootNetworkDir,
	)
	if err != nil {
		tc.DeferCleanup(func() {
			tc.Log().Info("shutting down network")
			ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout)
			defer cancel()
			require.NoError(network.Stop(ctx))
		})
		require.NoError(err, "failed to bootstrap network")
	}

	tc.Log().Info("network started successfully")

	symlinkPath, err := tmpnet.GetReusableNetworkPathForOwner(network.Owner)
	require.NoError(err)

	if networkCmd == ReuseNetworkCmd || networkCmd == RestartNetworkCmd {
		// Symlink the path of the created network to the default owner path (e.g. latest_avalanchego-e2e)
		// to enable easy discovery for reuse.
		require.NoError(os.Symlink(network.Dir, symlinkPath))
		tc.Log().Info("symlinked network dir for reuse",
			zap.String("networkDir", network.Dir),
			zap.String("symlinkPath", symlinkPath),
		)
	}

	tc.DeferCleanup(func() {
		if networkCmd == ReuseNetworkCmd || networkCmd == RestartNetworkCmd {
			tc.Log().Info("skipping shutdown for network intended for reuse",
				zap.String("networkDir", network.Dir),
				zap.String("symlinkPath", symlinkPath),
			)
			return
		}

		if networkCmd == StartNetworkCmd {
			tc.Log().Info("skipping shutdown for --start-network",
				zap.String("networkDir", network.Dir),
			)
			return
		}

		if shutdownDelay > 0 {
			tc.Log().Info("delaying network shutdown to ensure final metrics scrape",
				zap.Duration("delay", shutdownDelay),
			)
			time.Sleep(shutdownDelay)
		}

		tc.Log().Info("shutting down network")
		ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout)
		defer cancel()
		require.NoError(network.Stop(ctx))
	})
}

// NewPChainFeeCalculatorFromContext returns either a static or dynamic fee
// calculator depending on the provided context.
func NewPChainFeeCalculatorFromContext(context *builder.Context) fee.Calculator {
	if context.GasPrice != 0 {
		return fee.NewDynamicCalculator(context.ComplexityWeights, context.GasPrice)
	}
	return fee.NewSimpleCalculator(0)
}

// GetRepoRootPath strips the provided suffix from the current working
// directory. If the test binary is executed from the root of the repo, the
// result will be the repo root.
func GetRepoRootPath(suffix string) (string, error) {
	// - When executed via a test binary, the working directory will be wherever
	// the binary is executed from, but scripts should require execution from
	// the repo root.
	//
	// - When executed via ginkgo (nicer for development + supports
	// parallel execution) the working directory will always be the
	// target path (e.g. [repo root]./tests/bootstrap/e2e) and getting the repo
	// root will require stripping the target path suffix.
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(cwd, suffix), nil
}
