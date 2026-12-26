//SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

// The roles are None (0), Blocked (1), Admin (2) and Manager (3). An address has one role.
// Only a Blocked address is not able to send transactions.
interface ITxBlockList {
    event RoleSet(uint256 indexed role, address indexed account, address indexed sender, uint256 oldRole);

    // Set [addr] to have the admin role. Only an admin can call this function.
    function setAdmin(address addr) external;

    // Set [addr] to have the manager role. Only an admin can call this function.
    function setManager(address addr) external;

    // Block transactions that [addr] sends. This replaces the role of [addr].
    // An admin can block any address except its own.
    // A manager can block only an address that has no role.
    function setBlocked(address addr) external;

    // Remove the role of [addr]. This unblocks a blocked address.
    // An admin can change any address except its own.
    // A manager can change only a blocked address.
    function setNone(address addr) external;

    // Read the role of [addr].
    function readBlockList(address addr) external view returns (uint256 role);
}
