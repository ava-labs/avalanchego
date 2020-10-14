// (c) 2019-2020, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package dilithium4fx

import (
	"testing"
)

func TestInputVerifyNil(t *testing.T) {
	in := (*Input)(nil)
	if err := in.Verify(); err == nil {
		t.Fatalf("Input.Verify should have returned an error due to an nil input")
	}
}
