// Code generated - DO NOT EDIT.
// This file is a generated binding and any manual changes will be lost.

package bindings

import (
	"errors"
	"math/big"
	"strings"

	ethereum "github.com/ava-labs/libevm"
	"github.com/ava-labs/libevm/accounts/abi"
	"github.com/ava-labs/avalanchego/graft/subnet-evm/accounts/abi/bind"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/event"
)

// Reference imports to suppress errors if they are not otherwise used.
var (
	_ = errors.New
	_ = big.NewInt
	_ = strings.NewReader
	_ = ethereum.NotFound
	_ = bind.Bind
	_ = common.Big1
	_ = types.BloomLookup
	_ = event.NewSubscription
	_ = abi.ConvertType
)

// ITxBlockListMetaData contains all meta data concerning the ITxBlockList contract.
var ITxBlockListMetaData = &bind.MetaData{
	ABI: "[{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"uint256\",\"name\":\"role\",\"type\":\"uint256\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"account\",\"type\":\"address\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"sender\",\"type\":\"address\"},{\"indexed\":false,\"internalType\":\"uint256\",\"name\":\"oldRole\",\"type\":\"uint256\"}],\"name\":\"RoleSet\",\"type\":\"event\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"addr\",\"type\":\"address\"}],\"name\":\"readBlockList\",\"outputs\":[{\"internalType\":\"uint256\",\"name\":\"role\",\"type\":\"uint256\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"addr\",\"type\":\"address\"}],\"name\":\"setAdmin\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"addr\",\"type\":\"address\"}],\"name\":\"setBlocked\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"addr\",\"type\":\"address\"}],\"name\":\"setManager\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"addr\",\"type\":\"address\"}],\"name\":\"setNone\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"}]",
}

// ITxBlockListABI is the input ABI used to generate the binding from.
// Deprecated: Use ITxBlockListMetaData.ABI instead.
var ITxBlockListABI = ITxBlockListMetaData.ABI

// ITxBlockList is an auto generated Go binding around an Ethereum contract.
type ITxBlockList struct {
	ITxBlockListCaller     // Read-only binding to the contract
	ITxBlockListTransactor // Write-only binding to the contract
	ITxBlockListFilterer   // Log filterer for contract events
}

// ITxBlockListCaller is an auto generated read-only Go binding around an Ethereum contract.
type ITxBlockListCaller struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// ITxBlockListTransactor is an auto generated write-only Go binding around an Ethereum contract.
type ITxBlockListTransactor struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// ITxBlockListFilterer is an auto generated log filtering Go binding around an Ethereum contract events.
type ITxBlockListFilterer struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// ITxBlockListSession is an auto generated Go binding around an Ethereum contract,
// with pre-set call and transact options.
type ITxBlockListSession struct {
	Contract     *ITxBlockList     // Generic contract binding to set the session for
	CallOpts     bind.CallOpts     // Call options to use throughout this session
	TransactOpts bind.TransactOpts // Transaction auth options to use throughout this session
}

// ITxBlockListCallerSession is an auto generated read-only Go binding around an Ethereum contract,
// with pre-set call options.
type ITxBlockListCallerSession struct {
	Contract *ITxBlockListCaller // Generic contract caller binding to set the session for
	CallOpts bind.CallOpts       // Call options to use throughout this session
}

// ITxBlockListTransactorSession is an auto generated write-only Go binding around an Ethereum contract,
// with pre-set transact options.
type ITxBlockListTransactorSession struct {
	Contract     *ITxBlockListTransactor // Generic contract transactor binding to set the session for
	TransactOpts bind.TransactOpts       // Transaction auth options to use throughout this session
}

// ITxBlockListRaw is an auto generated low-level Go binding around an Ethereum contract.
type ITxBlockListRaw struct {
	Contract *ITxBlockList // Generic contract binding to access the raw methods on
}

// ITxBlockListCallerRaw is an auto generated low-level read-only Go binding around an Ethereum contract.
type ITxBlockListCallerRaw struct {
	Contract *ITxBlockListCaller // Generic read-only contract binding to access the raw methods on
}

// ITxBlockListTransactorRaw is an auto generated low-level write-only Go binding around an Ethereum contract.
type ITxBlockListTransactorRaw struct {
	Contract *ITxBlockListTransactor // Generic write-only contract binding to access the raw methods on
}

// NewITxBlockList creates a new instance of ITxBlockList, bound to a specific deployed contract.
func NewITxBlockList(address common.Address, backend bind.ContractBackend) (*ITxBlockList, error) {
	contract, err := bindITxBlockList(address, backend, backend, backend)
	if err != nil {
		return nil, err
	}
	return &ITxBlockList{ITxBlockListCaller: ITxBlockListCaller{contract: contract}, ITxBlockListTransactor: ITxBlockListTransactor{contract: contract}, ITxBlockListFilterer: ITxBlockListFilterer{contract: contract}}, nil
}

// NewITxBlockListCaller creates a new read-only instance of ITxBlockList, bound to a specific deployed contract.
func NewITxBlockListCaller(address common.Address, caller bind.ContractCaller) (*ITxBlockListCaller, error) {
	contract, err := bindITxBlockList(address, caller, nil, nil)
	if err != nil {
		return nil, err
	}
	return &ITxBlockListCaller{contract: contract}, nil
}

// NewITxBlockListTransactor creates a new write-only instance of ITxBlockList, bound to a specific deployed contract.
func NewITxBlockListTransactor(address common.Address, transactor bind.ContractTransactor) (*ITxBlockListTransactor, error) {
	contract, err := bindITxBlockList(address, nil, transactor, nil)
	if err != nil {
		return nil, err
	}
	return &ITxBlockListTransactor{contract: contract}, nil
}

// NewITxBlockListFilterer creates a new log filterer instance of ITxBlockList, bound to a specific deployed contract.
func NewITxBlockListFilterer(address common.Address, filterer bind.ContractFilterer) (*ITxBlockListFilterer, error) {
	contract, err := bindITxBlockList(address, nil, nil, filterer)
	if err != nil {
		return nil, err
	}
	return &ITxBlockListFilterer{contract: contract}, nil
}

// bindITxBlockList binds a generic wrapper to an already deployed contract.
func bindITxBlockList(address common.Address, caller bind.ContractCaller, transactor bind.ContractTransactor, filterer bind.ContractFilterer) (*bind.BoundContract, error) {
	parsed, err := ITxBlockListMetaData.GetAbi()
	if err != nil {
		return nil, err
	}
	return bind.NewBoundContract(address, *parsed, caller, transactor, filterer), nil
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_ITxBlockList *ITxBlockListRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _ITxBlockList.Contract.ITxBlockListCaller.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_ITxBlockList *ITxBlockListRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _ITxBlockList.Contract.ITxBlockListTransactor.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_ITxBlockList *ITxBlockListRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _ITxBlockList.Contract.ITxBlockListTransactor.contract.Transact(opts, method, params...)
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_ITxBlockList *ITxBlockListCallerRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _ITxBlockList.Contract.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_ITxBlockList *ITxBlockListTransactorRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _ITxBlockList.Contract.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_ITxBlockList *ITxBlockListTransactorRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _ITxBlockList.Contract.contract.Transact(opts, method, params...)
}

// ReadBlockList is a free data retrieval call binding the contract method 0xc22308c2.
//
// Solidity: function readBlockList(address addr) view returns(uint256 role)
func (_ITxBlockList *ITxBlockListCaller) ReadBlockList(opts *bind.CallOpts, addr common.Address) (*big.Int, error) {
	var out []interface{}
	err := _ITxBlockList.contract.Call(opts, &out, "readBlockList", addr)

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// ReadBlockList is a free data retrieval call binding the contract method 0xc22308c2.
//
// Solidity: function readBlockList(address addr) view returns(uint256 role)
func (_ITxBlockList *ITxBlockListSession) ReadBlockList(addr common.Address) (*big.Int, error) {
	return _ITxBlockList.Contract.ReadBlockList(&_ITxBlockList.CallOpts, addr)
}

// ReadBlockList is a free data retrieval call binding the contract method 0xc22308c2.
//
// Solidity: function readBlockList(address addr) view returns(uint256 role)
func (_ITxBlockList *ITxBlockListCallerSession) ReadBlockList(addr common.Address) (*big.Int, error) {
	return _ITxBlockList.Contract.ReadBlockList(&_ITxBlockList.CallOpts, addr)
}

// SetAdmin is a paid mutator transaction binding the contract method 0x704b6c02.
//
// Solidity: function setAdmin(address addr) returns()
func (_ITxBlockList *ITxBlockListTransactor) SetAdmin(opts *bind.TransactOpts, addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.contract.Transact(opts, "setAdmin", addr)
}

// SetAdmin is a paid mutator transaction binding the contract method 0x704b6c02.
//
// Solidity: function setAdmin(address addr) returns()
func (_ITxBlockList *ITxBlockListSession) SetAdmin(addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.Contract.SetAdmin(&_ITxBlockList.TransactOpts, addr)
}

// SetAdmin is a paid mutator transaction binding the contract method 0x704b6c02.
//
// Solidity: function setAdmin(address addr) returns()
func (_ITxBlockList *ITxBlockListTransactorSession) SetAdmin(addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.Contract.SetAdmin(&_ITxBlockList.TransactOpts, addr)
}

// SetBlocked is a paid mutator transaction binding the contract method 0xd64c38ef.
//
// Solidity: function setBlocked(address addr) returns()
func (_ITxBlockList *ITxBlockListTransactor) SetBlocked(opts *bind.TransactOpts, addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.contract.Transact(opts, "setBlocked", addr)
}

// SetBlocked is a paid mutator transaction binding the contract method 0xd64c38ef.
//
// Solidity: function setBlocked(address addr) returns()
func (_ITxBlockList *ITxBlockListSession) SetBlocked(addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.Contract.SetBlocked(&_ITxBlockList.TransactOpts, addr)
}

// SetBlocked is a paid mutator transaction binding the contract method 0xd64c38ef.
//
// Solidity: function setBlocked(address addr) returns()
func (_ITxBlockList *ITxBlockListTransactorSession) SetBlocked(addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.Contract.SetBlocked(&_ITxBlockList.TransactOpts, addr)
}

// SetManager is a paid mutator transaction binding the contract method 0xd0ebdbe7.
//
// Solidity: function setManager(address addr) returns()
func (_ITxBlockList *ITxBlockListTransactor) SetManager(opts *bind.TransactOpts, addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.contract.Transact(opts, "setManager", addr)
}

// SetManager is a paid mutator transaction binding the contract method 0xd0ebdbe7.
//
// Solidity: function setManager(address addr) returns()
func (_ITxBlockList *ITxBlockListSession) SetManager(addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.Contract.SetManager(&_ITxBlockList.TransactOpts, addr)
}

// SetManager is a paid mutator transaction binding the contract method 0xd0ebdbe7.
//
// Solidity: function setManager(address addr) returns()
func (_ITxBlockList *ITxBlockListTransactorSession) SetManager(addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.Contract.SetManager(&_ITxBlockList.TransactOpts, addr)
}

// SetNone is a paid mutator transaction binding the contract method 0x8c6bfb3b.
//
// Solidity: function setNone(address addr) returns()
func (_ITxBlockList *ITxBlockListTransactor) SetNone(opts *bind.TransactOpts, addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.contract.Transact(opts, "setNone", addr)
}

// SetNone is a paid mutator transaction binding the contract method 0x8c6bfb3b.
//
// Solidity: function setNone(address addr) returns()
func (_ITxBlockList *ITxBlockListSession) SetNone(addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.Contract.SetNone(&_ITxBlockList.TransactOpts, addr)
}

// SetNone is a paid mutator transaction binding the contract method 0x8c6bfb3b.
//
// Solidity: function setNone(address addr) returns()
func (_ITxBlockList *ITxBlockListTransactorSession) SetNone(addr common.Address) (*types.Transaction, error) {
	return _ITxBlockList.Contract.SetNone(&_ITxBlockList.TransactOpts, addr)
}

// ITxBlockListRoleSetIterator is returned from FilterRoleSet and is used to iterate over the raw logs and unpacked data for RoleSet events raised by the ITxBlockList contract.
type ITxBlockListRoleSetIterator struct {
	Event *ITxBlockListRoleSet // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *ITxBlockListRoleSetIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(ITxBlockListRoleSet)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(ITxBlockListRoleSet)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *ITxBlockListRoleSetIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *ITxBlockListRoleSetIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// ITxBlockListRoleSet represents a RoleSet event raised by the ITxBlockList contract.
type ITxBlockListRoleSet struct {
	Role    *big.Int
	Account common.Address
	Sender  common.Address
	OldRole *big.Int
	Raw     types.Log // Blockchain specific contextual infos
}

// FilterRoleSet is a free log retrieval operation binding the contract event 0xcdb7ea01f00a414d78757bdb0f6391664ba3fedf987eed280927c1e7d695be3e.
//
// Solidity: event RoleSet(uint256 indexed role, address indexed account, address indexed sender, uint256 oldRole)
func (_ITxBlockList *ITxBlockListFilterer) FilterRoleSet(opts *bind.FilterOpts, role []*big.Int, account []common.Address, sender []common.Address) (*ITxBlockListRoleSetIterator, error) {

	var roleRule []interface{}
	for _, roleItem := range role {
		roleRule = append(roleRule, roleItem)
	}
	var accountRule []interface{}
	for _, accountItem := range account {
		accountRule = append(accountRule, accountItem)
	}
	var senderRule []interface{}
	for _, senderItem := range sender {
		senderRule = append(senderRule, senderItem)
	}

	logs, sub, err := _ITxBlockList.contract.FilterLogs(opts, "RoleSet", roleRule, accountRule, senderRule)
	if err != nil {
		return nil, err
	}
	return &ITxBlockListRoleSetIterator{contract: _ITxBlockList.contract, event: "RoleSet", logs: logs, sub: sub}, nil
}

// WatchRoleSet is a free log subscription operation binding the contract event 0xcdb7ea01f00a414d78757bdb0f6391664ba3fedf987eed280927c1e7d695be3e.
//
// Solidity: event RoleSet(uint256 indexed role, address indexed account, address indexed sender, uint256 oldRole)
func (_ITxBlockList *ITxBlockListFilterer) WatchRoleSet(opts *bind.WatchOpts, sink chan<- *ITxBlockListRoleSet, role []*big.Int, account []common.Address, sender []common.Address) (event.Subscription, error) {

	var roleRule []interface{}
	for _, roleItem := range role {
		roleRule = append(roleRule, roleItem)
	}
	var accountRule []interface{}
	for _, accountItem := range account {
		accountRule = append(accountRule, accountItem)
	}
	var senderRule []interface{}
	for _, senderItem := range sender {
		senderRule = append(senderRule, senderItem)
	}

	logs, sub, err := _ITxBlockList.contract.WatchLogs(opts, "RoleSet", roleRule, accountRule, senderRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(ITxBlockListRoleSet)
				if err := _ITxBlockList.contract.UnpackLog(event, "RoleSet", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseRoleSet is a log parse operation binding the contract event 0xcdb7ea01f00a414d78757bdb0f6391664ba3fedf987eed280927c1e7d695be3e.
//
// Solidity: event RoleSet(uint256 indexed role, address indexed account, address indexed sender, uint256 oldRole)
func (_ITxBlockList *ITxBlockListFilterer) ParseRoleSet(log types.Log) (*ITxBlockListRoleSet, error) {
	event := new(ITxBlockListRoleSet)
	if err := _ITxBlockList.contract.UnpackLog(event, "RoleSet", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}
