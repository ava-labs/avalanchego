// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package tracedvm

import "time"

func (vm *blockVM) SetExpectedProposerUntil(until time.Time) {
	if vm.proposerVM != nil {
		vm.proposerVM.SetExpectedProposerUntil(until)
	}
}
