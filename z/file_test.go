/*
 * SPDX-FileCopyrightText: © Hypermode Inc. <hello@hypermode.com>
 * SPDX-License-Identifier: Apache-2.0
 */
package z

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
)

func addr(b []byte) uintptr { return uintptr(unsafe.Pointer(&b[0])) }

// Nothing may point into a mapping after it is gone: the Go heap can grow into its address range.
// These compare with nil directly, because require.Nil would print the unmapped bytes and crash.
func TestNoReferenceToMappingAfterUnmap(t *testing.T) {
	open := func(t *testing.T) *MmapFile {
		m, err := OpenMmapFile(filepath.Join(t.TempDir(), "f"), os.O_RDWR|os.O_CREATE, 1<<20)
		require.ErrorIs(t, err, NewFile)
		return m
	}
	t.Run("Close", func(t *testing.T) {
		m := open(t)
		require.NoError(t, m.Close(-1))
		require.True(t, m.Data == nil)
		require.Error(t, m.Close(-1), "a second Close must not unmap the address range again")
	})
	t.Run("Delete", func(t *testing.T) {
		m := open(t)
		require.NoError(t, m.Delete())
		require.True(t, m.Data == nil)
	})
	t.Run("Buffer", func(t *testing.T) {
		b, err := NewBufferTmp(t.TempDir(), 1<<20)
		require.NoError(t, err)
		require.NoError(t, b.Release())
		require.True(t, b.buf == nil)
		require.True(t, b.mmapFile.Data == nil)
	})
	t.Run("Tree", func(t *testing.T) {
		tree, err := NewTreePersistent(filepath.Join(t.TempDir(), "tree"))
		require.NoError(t, err)
		require.NoError(t, tree.Close())
		require.True(t, tree.data == nil)
		require.True(t, tree.buffer.buf == nil)
	})
}
