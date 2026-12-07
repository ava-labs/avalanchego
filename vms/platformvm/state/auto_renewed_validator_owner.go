// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package state

import (
	"fmt"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/vms/platformvm/fx"
	"github.com/ava-labs/avalanchego/vms/platformvm/platform"
)

// autoRenewedOwnerKeyLen is the length of the database key of a rotated owner:
// the staker txID followed by one byte for the role.
const autoRenewedOwnerKeyLen = ids.IDLen + 1

// autoRenewedOwnerKey identifies one rotated owner of an auto-renewed
// validator. Auto-renewed validators keep their creation txID across cycles,
// so the key is stable for the lifetime of the validator.
type autoRenewedOwnerKey struct {
	txID ids.ID
	role platform.OwnerRole
}

func (k autoRenewedOwnerKey) Bytes() []byte {
	b := make([]byte, autoRenewedOwnerKeyLen)
	copy(b, k.txID[:])
	b[ids.IDLen] = byte(k.role)
	return b
}

func (s *State) GetAutoRenewedValidatorOwner(txID ids.ID, role platform.OwnerRole) (fx.Owner, error) {
	key := autoRenewedOwnerKey{txID: txID, role: role}
	if owner, modified := s.autoRenewedOwners[key]; modified {
		if owner == nil {
			return nil, database.ErrNotFound
		}
		return owner, nil
	}

	if ownerAndSize, cached := s.autoRenewedOwnerCache.Get(key); cached {
		if ownerAndSize.owner == nil {
			return nil, database.ErrNotFound
		}
		return ownerAndSize.owner, nil
	}

	ownerBytes, err := s.autoRenewedOwnerDB.Get(key.Bytes())
	if err == database.ErrNotFound {
		s.autoRenewedOwnerCache.Put(key, fxOwnerAndSize{})
		return nil, database.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	var owner fx.Owner
	if _, err := platform.GenesisCodec.Unmarshal(ownerBytes, &owner); err != nil {
		return nil, err
	}
	s.autoRenewedOwnerCache.Put(key, fxOwnerAndSize{
		owner: owner,
		size:  len(ownerBytes),
	})
	return owner, nil
}

func (s *State) SetAutoRenewedValidatorOwner(txID ids.ID, role platform.OwnerRole, owner fx.Owner) {
	s.autoRenewedOwners[autoRenewedOwnerKey{txID: txID, role: role}] = owner
}

func (s *State) DeleteAutoRenewedValidatorOwners(txID ids.ID) {
	for role := range platform.NumOwnerRoles {
		s.autoRenewedOwners[autoRenewedOwnerKey{txID: txID, role: role}] = nil
	}
}

func (s *State) writeAutoRenewedValidatorOwners() error {
	for key, owner := range s.autoRenewedOwners {
		delete(s.autoRenewedOwners, key)

		if owner == nil {
			s.autoRenewedOwnerCache.Put(key, fxOwnerAndSize{})
			if err := s.autoRenewedOwnerDB.Delete(key.Bytes()); err != nil {
				return fmt.Errorf("failed to delete auto-renewed validator owner: %w", err)
			}
			continue
		}

		ownerBytes, err := platform.GenesisCodec.Marshal(platform.CodecVersion, &owner)
		if err != nil {
			return fmt.Errorf("failed to marshal auto-renewed validator owner: %w", err)
		}

		s.autoRenewedOwnerCache.Put(key, fxOwnerAndSize{
			owner: owner,
			size:  len(ownerBytes),
		})

		if err := s.autoRenewedOwnerDB.Put(key.Bytes(), ownerBytes); err != nil {
			return fmt.Errorf("failed to write auto-renewed validator owner: %w", err)
		}
	}
	return nil
}

func (d *Diff) GetAutoRenewedValidatorOwner(txID ids.ID, role platform.OwnerRole) (fx.Owner, error) {
	if owner, modified := d.autoRenewedOwners[autoRenewedOwnerKey{txID: txID, role: role}]; modified {
		if owner == nil {
			return nil, database.ErrNotFound
		}
		return owner, nil
	}

	// If the owner was not modified in this diff, ask the parent state.
	parentState, ok := d.stateVersions.GetState(d.parentID)
	if !ok {
		return nil, ErrMissingParentState
	}
	return parentState.GetAutoRenewedValidatorOwner(txID, role)
}

func (d *Diff) SetAutoRenewedValidatorOwner(txID ids.ID, role platform.OwnerRole, owner fx.Owner) {
	d.autoRenewedOwners[autoRenewedOwnerKey{txID: txID, role: role}] = owner
	d.recordOp(func(c Chain) error {
		c.SetAutoRenewedValidatorOwner(txID, role, owner)
		return nil
	})
}

func (d *Diff) DeleteAutoRenewedValidatorOwners(txID ids.ID) {
	for role := range platform.NumOwnerRoles {
		d.autoRenewedOwners[autoRenewedOwnerKey{txID: txID, role: role}] = nil
	}
	d.recordOp(func(c Chain) error {
		c.DeleteAutoRenewedValidatorOwners(txID)
		return nil
	})
}
