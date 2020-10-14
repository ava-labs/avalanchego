// (c) 2019-2020, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package avm

import (
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ava-labs/avalanchego/api/keystore"
	"github.com/ava-labs/avalanchego/chains/atomic"
	"github.com/ava-labs/avalanchego/database/memdb"
	"github.com/ava-labs/avalanchego/database/mockdb"
	"github.com/ava-labs/avalanchego/database/prefixdb"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/utils/crypto"
	"github.com/ava-labs/avalanchego/utils/formatting"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/units"
	"github.com/ava-labs/avalanchego/vms/components/avax"
	"github.com/ava-labs/avalanchego/vms/components/verify"
	"github.com/ava-labs/avalanchego/vms/nftfx"
	"github.com/ava-labs/avalanchego/vms/propertyfx"
	"github.com/ava-labs/avalanchego/vms/secp256k1fx"
)

var networkID uint32 = 10
var chainID = ids.NewID([32]byte{5, 4, 3, 2, 1})
var platformChainID = ids.Empty.Prefix(0)

var keys []*crypto.PrivateKeySECP256K1R
var qKeys []*crypto.PrivateKeyDILITHIUM4
var asset = ids.NewID([32]byte{1, 2, 3})
var username = "bobby"
var password = "StrnasfqewiurPasswdn56d"

func init() {
	cb58 := formatting.CB58{}
	factory := crypto.FactorySECP256K1R{}
	qFactory := crypto.FactoryDILITHIUM4{}

	for _, key := range []string{
		"24jUJ9vZexUM6expyMcT48LBx27k1m7xpraoV62oSQAHdziao5",
		"2MMvUMsxx6zsHSNXJdFD8yc5XkancvwyKPwpw4xUK3TCGDuNBY",
		"cxb7KpGWhDMALTjNNSJ7UQkkomPesyWAPUaWRGdyeBNzR6f35",
	} {
		_ = cb58.FromString(key)
		pk, _ := factory.ToPrivateKey(cb58.Bytes)
		keys = append(keys, pk.(*crypto.PrivateKeySECP256K1R))
	}

	for _, key := range []string{
		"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",
	} {
		_ = cb58.FromString(key)
		pk, _ := qFactory.ToPrivateKey(cb58.Bytes)
		qKeys = append(qKeys, pk.(*crypto.PrivateKeyDILITHIUM4))
	}
}

type snLookup struct {
	chainsToSubnet map[[32]byte]ids.ID
}

func (sn *snLookup) SubnetID(chainID ids.ID) (ids.ID, error) {
	subnetID, ok := sn.chainsToSubnet[chainID.Key()]
	if !ok {
		return ids.ID{}, errors.New("")
	}
	return subnetID, nil
}

func NewContext(t *testing.T) *snow.Context {
	genesisBytes := BuildGenesisTest(t)
	tx := GetFirstTxFromGenesisTest(genesisBytes, t)

	ctx := snow.DefaultContextTest()
	ctx.NetworkID = networkID
	ctx.ChainID = chainID
	ctx.AVAXAssetID = tx.ID()
	ctx.XChainID = ids.Empty.Prefix(0)
	aliaser := ctx.BCLookup.(*ids.Aliaser)
	aliaser.Alias(chainID, "X")
	aliaser.Alias(chainID, chainID.String())
	aliaser.Alias(platformChainID, "P")
	aliaser.Alias(platformChainID, platformChainID.String())

	sn := &snLookup{
		chainsToSubnet: make(map[[32]byte]ids.ID),
	}
	sn.chainsToSubnet[chainID.Key()] = ctx.SubnetID
	sn.chainsToSubnet[platformChainID.Key()] = ctx.SubnetID
	ctx.SNLookup = sn
	return ctx
}

func GetFirstTxFromGenesisTest(genesisBytes []byte, t *testing.T) *Tx {
	c := setupCodec()
	genesis := Genesis{}
	if err := c.Unmarshal(genesisBytes, &genesis); err != nil {
		t.Fatal(err)
	}

	if len(genesis.Txs) == 0 {
		t.Fatal("genesis tx didn't have any txs")
	}

	genesisTx := genesis.Txs[0]
	if len(genesisTx.Outs) != 0 {
		t.Fatal("genesis tx can't have non-new assets")
	}

	tx := Tx{
		UnsignedTx: &genesisTx.CreateAssetTx,
	}
	if err := tx.SignSECP256K1Fx(c, nil); err != nil {
		t.Fatal(err)
	}

	return &tx
}

func BuildGenesisTest(t *testing.T) []byte {
	ss := StaticService{}

	addr0, _ := formatting.FormatBech32(testHRP, keys[0].PublicKey().Address().Bytes())
	addr1, _ := formatting.FormatBech32(testHRP, keys[1].PublicKey().Address().Bytes())
	addr2, _ := formatting.FormatBech32(testHRP, keys[2].PublicKey().Address().Bytes())

	args := BuildGenesisArgs{GenesisData: map[string]AssetDefinition{
		"asset1": {
			Name:   "myFixedCapAsset",
			Symbol: "MFCA",
			InitialState: map[string][]interface{}{
				"fixedCap": {
					Holder{
						Amount:  100000,
						Address: addr0,
					},
					Holder{
						Amount:  100000,
						Address: addr0,
					},
					Holder{
						Amount:  50000,
						Address: addr0,
					},
					Holder{
						Amount:  50000,
						Address: addr0,
					},
				},
			},
		},
		"asset2": {
			Name:   "myVarCapAsset",
			Symbol: "MVCA",
			InitialState: map[string][]interface{}{
				"variableCap": {
					Owners{
						Threshold: 1,
						Minters: []string{
							addr0,
							addr1,
						},
					},
					Owners{
						Threshold: 2,
						Minters: []string{
							addr0,
							addr1,
							addr2,
						},
					},
				},
			},
		},
		"asset3": {
			Name: "myOtherVarCapAsset",
			InitialState: map[string][]interface{}{
				"variableCap": {
					Owners{
						Threshold: 1,
						Minters: []string{
							addr0,
						},
					},
				},
			},
		},
	}}
	reply := BuildGenesisReply{}
	err := ss.BuildGenesis(nil, &args, &reply)
	if err != nil {
		t.Fatal(err)
	}

	return reply.Bytes.Bytes
}

func GenesisVM(t *testing.T) ([]byte, chan common.Message, *VM, *atomic.Memory) {
	genesisBytes := BuildGenesisTest(t)
	ctx := NewContext(t)

	baseDB := memdb.New()

	m := &atomic.Memory{}
	m.Initialize(logging.NoLog{}, prefixdb.New([]byte{0}, baseDB))
	ctx.SharedMemory = m.NewSharedMemory(ctx.ChainID)

	// NB: this lock is intentionally left locked when this function returns.
	// The caller of this function is responsible for unlocking.
	ctx.Lock.Lock()

	userKeystore := keystore.CreateTestKeystore()
	if err := userKeystore.AddUser(username, password); err != nil {
		t.Fatal(err)
	}
	ctx.Keystore = userKeystore.NewBlockchainKeyStore(ctx.ChainID)

	issuer := make(chan common.Message, 1)
	vm := &VM{}
	err := vm.Initialize(
		ctx,
		prefixdb.New([]byte{1}, baseDB),
		genesisBytes,
		issuer,
		[]*common.Fx{
			{
				ID: ids.Empty,
				Fx: &secp256k1fx.Fx{},
			},
			{
				ID: nftfx.ID,
				Fx: &nftfx.Fx{},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	vm.batchTimeout = 0

	if err := vm.Bootstrapping(); err != nil {
		t.Fatal(err)
	}

	if err := vm.Bootstrapped(); err != nil {
		t.Fatal(err)
	}

	return genesisBytes, issuer, vm, m
}

func NewTx(t *testing.T, genesisBytes []byte, vm *VM) *Tx {
	genesisTx := GetFirstTxFromGenesisTest(genesisBytes, t)

	newTx := &Tx{UnsignedTx: &BaseTx{BaseTx: avax.BaseTx{
		NetworkID:    networkID,
		BlockchainID: chainID,
		Ins: []*avax.TransferableInput{{
			UTXOID: avax.UTXOID{
				TxID:        genesisTx.ID(),
				OutputIndex: 1,
			},
			Asset: avax.Asset{ID: genesisTx.ID()},
			In: &secp256k1fx.TransferInput{
				Amt: 50000,
				Input: secp256k1fx.Input{
					SigIndices: []uint32{
						0,
					},
				},
			},
		}},
	}}}
	if err := newTx.SignSECP256K1Fx(vm.codec, [][]*crypto.PrivateKeySECP256K1R{{keys[0]}}); err != nil {
		t.Fatal(err)
	}
	return newTx
}

func TestTxSerialization(t *testing.T) {
	expected := []byte{
		// Codec version:
		0x00, 0x00,
		// txID:
		0x00, 0x00, 0x00, 0x01,
		// networkID:
		0x00, 0x00, 0x00, 0x0a,
		// chainID:
		0x05, 0x04, 0x03, 0x02, 0x01, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		// number of outs:
		0x00, 0x00, 0x00, 0x03,
		// output[0]:
		// assetID:
		0x01, 0x02, 0x03, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		// fxID:
		0x00, 0x00, 0x00, 0x07,
		// secp256k1 Transferable Output:
		// amount:
		0x00, 0x00, 0x12, 0x30, 0x9c, 0xe5, 0x40, 0x00,
		// locktime:
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		// threshold:
		0x00, 0x00, 0x00, 0x01,
		// number of addresses
		0x00, 0x00, 0x00, 0x01,
		// address[0]
		0xfc, 0xed, 0xa8, 0xf9, 0x0f, 0xcb, 0x5d, 0x30,
		0x61, 0x4b, 0x99, 0xd7, 0x9f, 0xc4, 0xba, 0xa2,
		0x93, 0x07, 0x76, 0x26,
		// output[1]:
		// assetID:
		0x01, 0x02, 0x03, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		// fxID:
		0x00, 0x00, 0x00, 0x07,
		// secp256k1 Transferable Output:
		// amount:
		0x00, 0x00, 0x12, 0x30, 0x9c, 0xe5, 0x40, 0x00,
		// locktime:
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		// threshold:
		0x00, 0x00, 0x00, 0x01,
		// number of addresses:
		0x00, 0x00, 0x00, 0x01,
		// address[0]:
		0x6e, 0xad, 0x69, 0x3c, 0x17, 0xab, 0xb1, 0xbe,
		0x42, 0x2b, 0xb5, 0x0b, 0x30, 0xb9, 0x71, 0x1f,
		0xf9, 0x8d, 0x66, 0x7e,
		// output[2]:
		// assetID:
		0x01, 0x02, 0x03, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		// fxID:
		0x00, 0x00, 0x00, 0x07,
		// secp256k1 Transferable Output:
		// amount:
		0x00, 0x00, 0x12, 0x30, 0x9c, 0xe5, 0x40, 0x00,
		// locktime:
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		// threshold:
		0x00, 0x00, 0x00, 0x01,
		// number of addresses:
		0x00, 0x00, 0x00, 0x01,
		// address[0]:
		0xf2, 0x42, 0x08, 0x46, 0x87, 0x6e, 0x69, 0xf4,
		0x73, 0xdd, 0xa2, 0x56, 0x17, 0x29, 0x67, 0xe9,
		0x92, 0xf0, 0xee, 0x31,
		// number of inputs:
		0x00, 0x00, 0x00, 0x00,
		// Memo length:
		0x00, 0x00, 0x00, 0x04,
		// Memo:
		0x00, 0x01, 0x02, 0x03,
		// name length:
		0x00, 0x04,
		// name:
		'n', 'a', 'm', 'e',
		// symbol length:
		0x00, 0x04,
		// symbol:
		's', 'y', 'm', 'b',
		// denomination
		0x00,
		// number of initial states:
		0x00, 0x00, 0x00, 0x01,
		// fx index:
		0x00, 0x00, 0x00, 0x00,
		// number of outputs:
		0x00, 0x00, 0x00, 0x01,
		// fxID:
		0x00, 0x00, 0x00, 0x06,
		// secp256k1 Mint Output:
		// locktime:
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		// threshold:
		0x00, 0x00, 0x00, 0x01,
		// number of addresses:
		0x00, 0x00, 0x00, 0x01,
		// address[0]:
		0xfc, 0xed, 0xa8, 0xf9, 0x0f, 0xcb, 0x5d, 0x30,
		0x61, 0x4b, 0x99, 0xd7, 0x9f, 0xc4, 0xba, 0xa2,
		0x93, 0x07, 0x76, 0x26,
		// number of credentials:
		0x00, 0x00, 0x00, 0x00,
	}

	unsignedTx := &CreateAssetTx{
		BaseTx: BaseTx{BaseTx: avax.BaseTx{
			NetworkID:    networkID,
			BlockchainID: chainID,
			Memo:         []byte{0x00, 0x01, 0x02, 0x03},
		}},
		Name:         "name",
		Symbol:       "symb",
		Denomination: 0,
		States: []*InitialState{
			{
				FxID: 0,
				Outs: []verify.State{
					&secp256k1fx.MintOutput{
						OutputOwners: secp256k1fx.OutputOwners{
							Threshold: 1,
							Addrs:     []ids.ShortID{keys[0].PublicKey().Address()},
						},
					},
				},
			},
		},
	}
	tx := &Tx{UnsignedTx: unsignedTx}
	for _, key := range keys {
		addr := key.PublicKey().Address()

		unsignedTx.Outs = append(unsignedTx.Outs, &avax.TransferableOutput{
			Asset: avax.Asset{ID: asset},
			Out: &secp256k1fx.TransferOutput{
				Amt: 20 * units.KiloAvax,
				OutputOwners: secp256k1fx.OutputOwners{
					Threshold: 1,
					Addrs:     []ids.ShortID{addr},
				},
			},
		})
	}

	c := setupCodec()
	if err := tx.SignSECP256K1Fx(c, nil); err != nil {
		t.Fatal(err)
	}

	result := tx.Bytes()
	if !bytes.Equal(expected, result) {
		t.Fatalf("\nExpected: 0x%x\nResult:   0x%x", expected, result)
	}
}

func TestInvalidGenesis(t *testing.T) {
	vm := &VM{}
	ctx := NewContext(t)
	ctx.Lock.Lock()
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	err := vm.Initialize(
		/*context=*/ ctx,
		/*db=*/ memdb.New(),
		/*genesisState=*/ nil,
		/*engineMessenger=*/ make(chan common.Message, 1),
		/*fxs=*/ nil,
	)
	if err == nil {
		t.Fatalf("Should have errored due to an invalid genesis")
	}
}

func TestInvalidFx(t *testing.T) {
	vm := &VM{}
	ctx := NewContext(t)
	ctx.Lock.Lock()
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	genesisBytes := BuildGenesisTest(t)
	err := vm.Initialize(
		/*context=*/ ctx,
		/*db=*/ memdb.New(),
		/*genesisState=*/ genesisBytes,
		/*engineMessenger=*/ make(chan common.Message, 1),
		/*fxs=*/ []*common.Fx{
			nil,
		},
	)
	if err == nil {
		t.Fatalf("Should have errored due to an invalid interface")
	}
}

func TestFxInitializationFailure(t *testing.T) {
	vm := &VM{}
	ctx := NewContext(t)
	ctx.Lock.Lock()
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	genesisBytes := BuildGenesisTest(t)
	err := vm.Initialize(
		/*context=*/ ctx,
		/*db=*/ memdb.New(),
		/*genesisState=*/ genesisBytes,
		/*engineMessenger=*/ make(chan common.Message, 1),
		/*fxs=*/ []*common.Fx{{
			ID: ids.Empty,
			Fx: &FxTest{
				InitializeF: func(interface{}) error {
					return errUnknownFx
				},
			},
		}},
	)
	if err == nil {
		t.Fatalf("Should have errored due to an invalid fx initialization")
	}
}

func TestIssueTx(t *testing.T) {
	genesisBytes, issuer, vm, _ := GenesisVM(t)
	ctx := vm.ctx
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	newTx := NewTx(t, genesisBytes, vm)

	txID, err := vm.IssueTx(newTx.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !txID.Equals(newTx.ID()) {
		t.Fatalf("Issue Tx returned wrong TxID")
	}
	ctx.Lock.Unlock()

	msg := <-issuer
	if msg != common.PendingTxs {
		t.Fatalf("Wrong message")
	}
	ctx.Lock.Lock()

	if txs := vm.PendingTxs(); len(txs) != 1 {
		t.Fatalf("Should have returned %d tx(s)", 1)
	}
}

func TestGenesisGetUTXOs(t *testing.T) {
	_, _, vm, _ := GenesisVM(t)
	ctx := vm.ctx
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	addr := keys[0].PublicKey().Address()

	addrs := ids.ShortSet{}
	addrs.Add(addr)
	utxos, _, _, err := vm.GetUTXOs(addrs, ids.ShortEmpty, ids.Empty, -1)
	if err != nil {
		t.Fatal(err)
	}

	if len(utxos) != 7 {
		t.Fatalf("Wrong number of utxos. Expected (%d) returned (%d)", 7, len(utxos))
	}
}

// Test issuing a transaction that consumes a currently pending UTXO. The
// transaction should be issued successfully.
func TestIssueDependentTx(t *testing.T) {
	genesisBytes, issuer, vm, _ := GenesisVM(t)
	ctx := vm.ctx
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	genesisTx := GetFirstTxFromGenesisTest(genesisBytes, t)

	key := keys[0]

	firstTx := &Tx{UnsignedTx: &BaseTx{BaseTx: avax.BaseTx{
		NetworkID:    networkID,
		BlockchainID: chainID,
		Ins: []*avax.TransferableInput{{
			UTXOID: avax.UTXOID{
				TxID:        genesisTx.ID(),
				OutputIndex: 1,
			},
			Asset: avax.Asset{ID: genesisTx.ID()},
			In: &secp256k1fx.TransferInput{
				Amt: 50000,
				Input: secp256k1fx.Input{
					SigIndices: []uint32{
						0,
					},
				},
			},
		}},
		Outs: []*avax.TransferableOutput{{
			Asset: avax.Asset{ID: genesisTx.ID()},
			Out: &secp256k1fx.TransferOutput{
				Amt: 50000,
				OutputOwners: secp256k1fx.OutputOwners{
					Threshold: 1,
					Addrs:     []ids.ShortID{key.PublicKey().Address()},
				},
			},
		}},
	}}}
	if err := firstTx.SignSECP256K1Fx(vm.codec, [][]*crypto.PrivateKeySECP256K1R{{key}}); err != nil {
		t.Fatal(err)
	}

	if _, err := vm.IssueTx(firstTx.Bytes()); err != nil {
		t.Fatal(err)
	}

	secondTx := &Tx{UnsignedTx: &BaseTx{BaseTx: avax.BaseTx{
		NetworkID:    networkID,
		BlockchainID: chainID,
		Ins: []*avax.TransferableInput{{
			UTXOID: avax.UTXOID{
				TxID:        firstTx.ID(),
				OutputIndex: 0,
			},
			Asset: avax.Asset{ID: genesisTx.ID()},
			In: &secp256k1fx.TransferInput{
				Amt: 50000,
				Input: secp256k1fx.Input{
					SigIndices: []uint32{
						0,
					},
				},
			},
		}},
	}}}
	if err := secondTx.SignSECP256K1Fx(vm.codec, [][]*crypto.PrivateKeySECP256K1R{{key}}); err != nil {
		t.Fatal(err)
	}

	if _, err := vm.IssueTx(secondTx.Bytes()); err != nil {
		t.Fatal(err)
	}
	ctx.Lock.Unlock()

	msg := <-issuer
	if msg != common.PendingTxs {
		t.Fatalf("Wrong message")
	}
	ctx.Lock.Lock()

	if txs := vm.PendingTxs(); len(txs) != 2 {
		t.Fatalf("Should have returned %d tx(s)", 2)
	}
}

// Test issuing a transaction that creates an NFT family
func TestIssueNFT(t *testing.T) {
	vm := &VM{}
	ctx := NewContext(t)
	ctx.Lock.Lock()
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	genesisBytes := BuildGenesisTest(t)
	issuer := make(chan common.Message, 1)
	err := vm.Initialize(
		ctx,
		memdb.New(),
		genesisBytes,
		issuer,
		[]*common.Fx{
			{
				ID: ids.Empty.Prefix(0),
				Fx: &secp256k1fx.Fx{},
			},
			{
				ID: ids.Empty.Prefix(1),
				Fx: &nftfx.Fx{},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	vm.batchTimeout = 0

	err = vm.Bootstrapping()
	if err != nil {
		t.Fatal(err)
	}

	err = vm.Bootstrapped()
	if err != nil {
		t.Fatal(err)
	}

	createAssetTx := &Tx{UnsignedTx: &CreateAssetTx{
		BaseTx: BaseTx{BaseTx: avax.BaseTx{
			NetworkID:    networkID,
			BlockchainID: chainID,
		}},
		Name:         "Team Rocket",
		Symbol:       "TR",
		Denomination: 0,
		States: []*InitialState{{
			FxID: 1,
			Outs: []verify.State{
				&nftfx.MintOutput{
					GroupID: 1,
					OutputOwners: secp256k1fx.OutputOwners{
						Threshold: 1,
						Addrs:     []ids.ShortID{keys[0].PublicKey().Address()},
					},
				},
				&nftfx.MintOutput{
					GroupID: 2,
					OutputOwners: secp256k1fx.OutputOwners{
						Threshold: 1,
						Addrs:     []ids.ShortID{keys[0].PublicKey().Address()},
					},
				},
			},
		}},
	}}
	if err := createAssetTx.SignSECP256K1Fx(vm.codec, nil); err != nil {
		t.Fatal(err)
	}

	if _, err = vm.IssueTx(createAssetTx.Bytes()); err != nil {
		t.Fatal(err)
	}

	mintNFTTx := &Tx{UnsignedTx: &OperationTx{
		BaseTx: BaseTx{BaseTx: avax.BaseTx{
			NetworkID:    networkID,
			BlockchainID: chainID,
		}},
		Ops: []*Operation{{
			Asset: avax.Asset{ID: createAssetTx.ID()},
			UTXOIDs: []*avax.UTXOID{{
				TxID:        createAssetTx.ID(),
				OutputIndex: 0,
			}},
			Op: &nftfx.MintOperation{
				MintInput: secp256k1fx.Input{
					SigIndices: []uint32{0},
				},
				GroupID: 1,
				Payload: []byte{'h', 'e', 'l', 'l', 'o'},
				Outputs: []*secp256k1fx.OutputOwners{{}},
			},
		}},
	}}
	if err := mintNFTTx.SignNFTFx(vm.codec, [][]*crypto.PrivateKeySECP256K1R{{keys[0]}}); err != nil {
		t.Fatal(err)
	}

	if _, err = vm.IssueTx(mintNFTTx.Bytes()); err != nil {
		t.Fatal(err)
	}

	transferNFTTx := &Tx{
		UnsignedTx: &OperationTx{
			BaseTx: BaseTx{BaseTx: avax.BaseTx{
				NetworkID:    networkID,
				BlockchainID: chainID,
			}},
			Ops: []*Operation{{
				Asset: avax.Asset{ID: createAssetTx.ID()},
				UTXOIDs: []*avax.UTXOID{{
					TxID:        mintNFTTx.ID(),
					OutputIndex: 0,
				}},
				Op: &nftfx.TransferOperation{
					Input: secp256k1fx.Input{},
					Output: nftfx.TransferOutput{
						GroupID:      1,
						Payload:      []byte{'h', 'e', 'l', 'l', 'o'},
						OutputOwners: secp256k1fx.OutputOwners{},
					},
				},
			}},
		},
		Creds: []verify.Verifiable{
			&nftfx.Credential{},
		},
	}
	if err := transferNFTTx.SignNFTFx(vm.codec, nil); err != nil {
		t.Fatal(err)
	}

	if _, err = vm.IssueTx(transferNFTTx.Bytes()); err != nil {
		t.Fatal(err)
	}
}

// Test issuing a transaction that creates an Property family
func TestIssueProperty(t *testing.T) {
	vm := &VM{}
	ctx := NewContext(t)
	ctx.Lock.Lock()
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	genesisBytes := BuildGenesisTest(t)
	issuer := make(chan common.Message, 1)
	err := vm.Initialize(
		ctx,
		memdb.New(),
		genesisBytes,
		issuer,
		[]*common.Fx{
			{
				ID: ids.Empty.Prefix(0),
				Fx: &secp256k1fx.Fx{},
			},
			{
				ID: ids.Empty.Prefix(1),
				Fx: &nftfx.Fx{},
			},
			{
				ID: ids.Empty.Prefix(2),
				Fx: &propertyfx.Fx{},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	vm.batchTimeout = 0

	err = vm.Bootstrapping()
	if err != nil {
		t.Fatal(err)
	}

	err = vm.Bootstrapped()
	if err != nil {
		t.Fatal(err)
	}

	createAssetTx := &Tx{UnsignedTx: &CreateAssetTx{
		BaseTx: BaseTx{BaseTx: avax.BaseTx{
			NetworkID:    networkID,
			BlockchainID: chainID,
		}},
		Name:         "Team Rocket",
		Symbol:       "TR",
		Denomination: 0,
		States: []*InitialState{{
			FxID: 2,
			Outs: []verify.State{
				&propertyfx.MintOutput{
					OutputOwners: secp256k1fx.OutputOwners{
						Threshold: 1,
						Addrs:     []ids.ShortID{keys[0].PublicKey().Address()},
					},
				},
			},
		}},
	}}
	if err := createAssetTx.SignSECP256K1Fx(vm.codec, nil); err != nil {
		t.Fatal(err)
	}

	if _, err = vm.IssueTx(createAssetTx.Bytes()); err != nil {
		t.Fatal(err)
	}

	mintPropertyTx := &Tx{UnsignedTx: &OperationTx{
		BaseTx: BaseTx{BaseTx: avax.BaseTx{
			NetworkID:    networkID,
			BlockchainID: chainID,
		}},
		Ops: []*Operation{{
			Asset: avax.Asset{ID: createAssetTx.ID()},
			UTXOIDs: []*avax.UTXOID{{
				TxID:        createAssetTx.ID(),
				OutputIndex: 0,
			}},
			Op: &propertyfx.MintOperation{
				MintInput: secp256k1fx.Input{
					SigIndices: []uint32{0},
				},
				MintOutput: propertyfx.MintOutput{
					OutputOwners: secp256k1fx.OutputOwners{
						Threshold: 1,
						Addrs:     []ids.ShortID{keys[0].PublicKey().Address()},
					},
				},
				OwnedOutput: propertyfx.OwnedOutput{},
			},
		}},
	}}

	unsignedBytes, err := vm.codec.Marshal(&mintPropertyTx.UnsignedTx)
	if err != nil {
		t.Fatal(err)
	}

	key := keys[0]
	sig, err := key.Sign(unsignedBytes)
	if err != nil {
		t.Fatal(err)
	}
	fixedSig := [crypto.SECP256K1RSigLen]byte{}
	copy(fixedSig[:], sig)

	mintPropertyTx.Creds = append(mintPropertyTx.Creds, &propertyfx.Credential{Credential: secp256k1fx.Credential{
		Sigs: [][crypto.SECP256K1RSigLen]byte{
			fixedSig,
		}},
	})

	signedBytes, err := vm.codec.Marshal(mintPropertyTx)
	if err != nil {
		t.Fatal(err)
	}
	mintPropertyTx.Initialize(unsignedBytes, signedBytes)

	if _, err = vm.IssueTx(mintPropertyTx.Bytes()); err != nil {
		t.Fatal(err)
	}

	burnPropertyTx := &Tx{UnsignedTx: &OperationTx{
		BaseTx: BaseTx{BaseTx: avax.BaseTx{
			NetworkID:    networkID,
			BlockchainID: chainID,
		}},
		Ops: []*Operation{{
			Asset: avax.Asset{ID: createAssetTx.ID()},
			UTXOIDs: []*avax.UTXOID{{
				TxID:        mintPropertyTx.ID(),
				OutputIndex: 1,
			}},
			Op: &propertyfx.BurnOperation{Input: secp256k1fx.Input{}},
		}},
	}}

	burnPropertyTx.Creds = append(burnPropertyTx.Creds, &propertyfx.Credential{})

	unsignedBytes, err = vm.codec.Marshal(burnPropertyTx.UnsignedTx)
	if err != nil {
		t.Fatal(err)
	}
	signedBytes, err = vm.codec.Marshal(burnPropertyTx)
	if err != nil {
		t.Fatal(err)
	}
	burnPropertyTx.Initialize(unsignedBytes, signedBytes)

	if _, err = vm.IssueTx(burnPropertyTx.Bytes()); err != nil {
		t.Fatal(err)
	}
}

func TestVMFormat(t *testing.T) {
	_, _, vm, _ := GenesisVM(t)
	defer func() {
		vm.Shutdown()
		vm.ctx.Lock.Unlock()
	}()

	tests := []struct {
		in       ids.ShortID
		expected string
	}{
		{ids.ShortEmpty, "X-testing1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqtu2yas"},
	}
	for _, test := range tests {
		t.Run(test.in.String(), func(t *testing.T) {
			addrStr, err := vm.FormatLocalAddress(test.in)
			if err != nil {
				t.Error(err)
			}
			if test.expected != addrStr {
				t.Errorf("Expected %q, got %q", test.expected, addrStr)
			}
		})
	}
}

func TestTxCached(t *testing.T) {
	genesisBytes, _, vm, _ := GenesisVM(t)
	ctx := vm.ctx
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	newTx := NewTx(t, genesisBytes, vm)
	txBytes := newTx.Bytes()

	_, err := vm.ParseTx(txBytes)
	assert.NoError(t, err)

	db := mockdb.New()
	called := new(bool)
	db.OnGet = func([]byte) ([]byte, error) {
		*called = true
		return nil, errors.New("")
	}
	vm.state.state.DB = db
	vm.state.state.Cache.Flush()

	_, err = vm.ParseTx(txBytes)
	assert.NoError(t, err)
	assert.False(t, *called, "shouldn't have called the DB")
}

func TestTxNotCached(t *testing.T) {
	genesisBytes, _, vm, _ := GenesisVM(t)
	ctx := vm.ctx
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	newTx := NewTx(t, genesisBytes, vm)
	txBytes := newTx.Bytes()

	_, err := vm.ParseTx(txBytes)
	assert.NoError(t, err)

	db := mockdb.New()
	called := new(bool)
	db.OnGet = func([]byte) ([]byte, error) {
		*called = true
		return nil, errors.New("")
	}
	db.OnPut = func([]byte, []byte) error { return nil }
	vm.state.state.DB = db
	vm.state.uniqueTx.Flush()
	vm.state.state.Cache.Flush()

	_, err = vm.ParseTx(txBytes)
	assert.NoError(t, err)
	assert.True(t, *called, "should have called the DB")
}

func TestTxVerifyAfterIssueTx(t *testing.T) {
	genesisBytes, issuer, vm, _ := GenesisVM(t)
	ctx := vm.ctx
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	genesisTx := GetFirstTxFromGenesisTest(genesisBytes, t)
	key := keys[0]
	firstTx := &Tx{UnsignedTx: &BaseTx{BaseTx: avax.BaseTx{
		NetworkID:    networkID,
		BlockchainID: chainID,
		Ins: []*avax.TransferableInput{{
			UTXOID: avax.UTXOID{
				TxID:        genesisTx.ID(),
				OutputIndex: 1,
			},
			Asset: avax.Asset{ID: genesisTx.ID()},
			In: &secp256k1fx.TransferInput{
				Amt: 50000,
				Input: secp256k1fx.Input{
					SigIndices: []uint32{
						0,
					},
				},
			},
		}},
		Outs: []*avax.TransferableOutput{{
			Asset: avax.Asset{ID: genesisTx.ID()},
			Out: &secp256k1fx.TransferOutput{
				Amt: 50000,
				OutputOwners: secp256k1fx.OutputOwners{
					Threshold: 1,
					Addrs:     []ids.ShortID{key.PublicKey().Address()},
				},
			},
		}},
	}}}
	if err := firstTx.SignSECP256K1Fx(vm.codec, [][]*crypto.PrivateKeySECP256K1R{{key}}); err != nil {
		t.Fatal(err)
	}

	secondTx := &Tx{UnsignedTx: &BaseTx{BaseTx: avax.BaseTx{
		NetworkID:    networkID,
		BlockchainID: chainID,
		Ins: []*avax.TransferableInput{{
			UTXOID: avax.UTXOID{
				TxID:        genesisTx.ID(),
				OutputIndex: 1,
			},
			Asset: avax.Asset{ID: genesisTx.ID()},
			In: &secp256k1fx.TransferInput{
				Amt: 50000,
				Input: secp256k1fx.Input{
					SigIndices: []uint32{
						0,
					},
				},
			},
		}},
		Outs: []*avax.TransferableOutput{{
			Asset: avax.Asset{ID: genesisTx.ID()},
			Out: &secp256k1fx.TransferOutput{
				Amt: 1,
				OutputOwners: secp256k1fx.OutputOwners{
					Threshold: 1,
					Addrs:     []ids.ShortID{key.PublicKey().Address()},
				},
			},
		}},
	}}}
	if err := secondTx.SignSECP256K1Fx(vm.codec, [][]*crypto.PrivateKeySECP256K1R{{key}}); err != nil {
		t.Fatal(err)
	}

	parsedSecondTx, err := vm.ParseTx(secondTx.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := parsedSecondTx.Verify(); err != nil {
		t.Fatal(err)
	}
	if _, err := vm.IssueTx(firstTx.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := parsedSecondTx.Accept(); err != nil {
		t.Fatal(err)
	}
	ctx.Lock.Unlock()

	msg := <-issuer
	if msg != common.PendingTxs {
		t.Fatalf("Wrong message")
	}
	ctx.Lock.Lock()

	txs := vm.PendingTxs()
	if len(txs) != 1 {
		t.Fatalf("Should have returned %d tx(s)", 1)
	}
	parsedFirstTx := txs[0]

	if err := parsedFirstTx.Verify(); err == nil {
		t.Fatalf("Should have errored due to a missing UTXO")
	}
}

func TestTxVerifyAfterGetTx(t *testing.T) {
	genesisBytes, _, vm, _ := GenesisVM(t)
	ctx := vm.ctx
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	genesisTx := GetFirstTxFromGenesisTest(genesisBytes, t)
	key := keys[0]
	firstTx := &Tx{UnsignedTx: &BaseTx{BaseTx: avax.BaseTx{
		NetworkID:    networkID,
		BlockchainID: chainID,
		Ins: []*avax.TransferableInput{{
			UTXOID: avax.UTXOID{
				TxID:        genesisTx.ID(),
				OutputIndex: 1,
			},
			Asset: avax.Asset{ID: genesisTx.ID()},
			In: &secp256k1fx.TransferInput{
				Amt: 50000,
				Input: secp256k1fx.Input{
					SigIndices: []uint32{
						0,
					},
				},
			},
		}},
		Outs: []*avax.TransferableOutput{{
			Asset: avax.Asset{ID: genesisTx.ID()},
			Out: &secp256k1fx.TransferOutput{
				Amt: 50000,
				OutputOwners: secp256k1fx.OutputOwners{
					Threshold: 1,
					Addrs:     []ids.ShortID{key.PublicKey().Address()},
				},
			},
		}},
	}}}
	if err := firstTx.SignSECP256K1Fx(vm.codec, [][]*crypto.PrivateKeySECP256K1R{{key}}); err != nil {
		t.Fatal(err)
	}

	secondTx := &Tx{UnsignedTx: &BaseTx{BaseTx: avax.BaseTx{
		NetworkID:    networkID,
		BlockchainID: chainID,
		Ins: []*avax.TransferableInput{{
			UTXOID: avax.UTXOID{
				TxID:        genesisTx.ID(),
				OutputIndex: 1,
			},
			Asset: avax.Asset{ID: genesisTx.ID()},
			In: &secp256k1fx.TransferInput{
				Amt: 50000,
				Input: secp256k1fx.Input{
					SigIndices: []uint32{
						0,
					},
				},
			},
		}},
		Outs: []*avax.TransferableOutput{{
			Asset: avax.Asset{ID: genesisTx.ID()},
			Out: &secp256k1fx.TransferOutput{
				Amt: 1,
				OutputOwners: secp256k1fx.OutputOwners{
					Threshold: 1,
					Addrs:     []ids.ShortID{key.PublicKey().Address()},
				},
			},
		}},
	}}}
	if err := secondTx.SignSECP256K1Fx(vm.codec, [][]*crypto.PrivateKeySECP256K1R{{key}}); err != nil {
		t.Fatal(err)
	}

	parsedSecondTx, err := vm.ParseTx(secondTx.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := parsedSecondTx.Verify(); err != nil {
		t.Fatal(err)
	}
	if _, err := vm.IssueTx(firstTx.Bytes()); err != nil {
		t.Fatal(err)
	}
	parsedFirstTx, err := vm.GetTx(firstTx.ID())
	if err != nil {
		t.Fatal(err)
	}
	if err := parsedSecondTx.Accept(); err != nil {
		t.Fatal(err)
	}
	if err := parsedFirstTx.Verify(); err == nil {
		t.Fatalf("Should have errored due to a missing UTXO")
	}
}

func TestTxVerifyAfterVerifyAncestorTx(t *testing.T) {
	genesisBytes, _, vm, _ := GenesisVM(t)
	ctx := vm.ctx
	defer func() {
		vm.Shutdown()
		ctx.Lock.Unlock()
	}()

	genesisTx := GetFirstTxFromGenesisTest(genesisBytes, t)
	key := keys[0]
	firstTx := &Tx{UnsignedTx: &BaseTx{BaseTx: avax.BaseTx{
		NetworkID:    networkID,
		BlockchainID: chainID,
		Ins: []*avax.TransferableInput{{
			UTXOID: avax.UTXOID{
				TxID:        genesisTx.ID(),
				OutputIndex: 1,
			},
			Asset: avax.Asset{ID: genesisTx.ID()},
			In: &secp256k1fx.TransferInput{
				Amt: 50000,
				Input: secp256k1fx.Input{
					SigIndices: []uint32{
						0,
					},
				},
			},
		}},
		Outs: []*avax.TransferableOutput{{
			Asset: avax.Asset{ID: genesisTx.ID()},
			Out: &secp256k1fx.TransferOutput{
				Amt: 50000,
				OutputOwners: secp256k1fx.OutputOwners{
					Threshold: 1,
					Addrs:     []ids.ShortID{key.PublicKey().Address()},
				},
			},
		}},
	}}}
	if err := firstTx.SignSECP256K1Fx(vm.codec, [][]*crypto.PrivateKeySECP256K1R{{key}}); err != nil {
		t.Fatal(err)
	}

	firstTxDescendant := &Tx{UnsignedTx: &BaseTx{BaseTx: avax.BaseTx{
		NetworkID:    networkID,
		BlockchainID: chainID,
		Ins: []*avax.TransferableInput{{
			UTXOID: avax.UTXOID{
				TxID:        firstTx.ID(),
				OutputIndex: 0,
			},
			Asset: avax.Asset{ID: genesisTx.ID()},
			In: &secp256k1fx.TransferInput{
				Amt: 50000,
				Input: secp256k1fx.Input{
					SigIndices: []uint32{
						0,
					},
				},
			},
		}},
		Outs: []*avax.TransferableOutput{{
			Asset: avax.Asset{ID: genesisTx.ID()},
			Out: &secp256k1fx.TransferOutput{
				Amt: 50000,
				OutputOwners: secp256k1fx.OutputOwners{
					Threshold: 1,
					Addrs:     []ids.ShortID{key.PublicKey().Address()},
				},
			},
		}},
	}}}
	if err := firstTxDescendant.SignSECP256K1Fx(vm.codec, [][]*crypto.PrivateKeySECP256K1R{{key}}); err != nil {
		t.Fatal(err)
	}

	secondTx := &Tx{UnsignedTx: &BaseTx{BaseTx: avax.BaseTx{
		NetworkID:    networkID,
		BlockchainID: chainID,
		Ins: []*avax.TransferableInput{{
			UTXOID: avax.UTXOID{
				TxID:        genesisTx.ID(),
				OutputIndex: 1,
			},
			Asset: avax.Asset{ID: genesisTx.ID()},
			In: &secp256k1fx.TransferInput{
				Amt: 50000,
				Input: secp256k1fx.Input{
					SigIndices: []uint32{
						0,
					},
				},
			},
		}},
		Outs: []*avax.TransferableOutput{{
			Asset: avax.Asset{ID: genesisTx.ID()},
			Out: &secp256k1fx.TransferOutput{
				Amt: 1,
				OutputOwners: secp256k1fx.OutputOwners{
					Threshold: 1,
					Addrs:     []ids.ShortID{key.PublicKey().Address()},
				},
			},
		}},
	}}}
	if err := secondTx.SignSECP256K1Fx(vm.codec, [][]*crypto.PrivateKeySECP256K1R{{key}}); err != nil {
		t.Fatal(err)
	}

	parsedSecondTx, err := vm.ParseTx(secondTx.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := parsedSecondTx.Verify(); err != nil {
		t.Fatal(err)
	}
	if _, err := vm.IssueTx(firstTx.Bytes()); err != nil {
		t.Fatal(err)
	}
	if _, err := vm.IssueTx(firstTxDescendant.Bytes()); err != nil {
		t.Fatal(err)
	}
	parsedFirstTx, err := vm.GetTx(firstTx.ID())
	if err != nil {
		t.Fatal(err)
	}
	if err := parsedSecondTx.Accept(); err != nil {
		t.Fatal(err)
	}
	if err := parsedFirstTx.Verify(); err == nil {
		t.Fatalf("Should have errored due to a missing UTXO")
	}
}
