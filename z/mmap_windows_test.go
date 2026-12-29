//go:build windows

/*
 * SPDX-FileCopyrightText: © Hypermode Inc. <hello@hypermode.com>
 * SPDX-License-Identifier: Apache-2.0
 */

package z

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

// validDataLength returns how many bytes of the file, from its start, NTFS has
// been given. What lies beyond reads as zeros after a power cut, whatever a
// mapping of the file shows until then.
func validDataLength(t *testing.T, path string) int64 {
	t.Helper()
	const fsctlQueryFileRegions = 0x90284
	const usageValidCachedData = 1 // the usage NTFS supports

	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	fi, err := f.Stat()
	require.NoError(t, err)

	type region struct {
		offset, length int64
		usage, _       uint32
	}
	in := region{length: fi.Size(), usage: usageValidCachedData}
	var out struct {
		flags, total, count, _ uint32
		regions                [16]region
	}
	var n uint32
	err = windows.DeviceIoControl(windows.Handle(f.Fd()), fsctlQueryFileRegions,
		(*byte)(unsafe.Pointer(&in)), uint32(unsafe.Sizeof(in)),
		(*byte)(unsafe.Pointer(&out)), uint32(unsafe.Sizeof(out)), &n, nil)
	if err == windows.ERROR_INVALID_FUNCTION || err == windows.ERROR_NOT_SUPPORTED {
		t.Skipf("the file system of %s does not report valid data: %v", path, err)
	}
	require.NoError(t, err)
	var valid int64
	for _, r := range out.regions[:out.count] {
		if r.usage&usageValidCachedData != 0 {
			valid = max(valid, r.offset+r.length)
		}
	}
	return valid
}

func TestMmapFileSyncWritesTheFile(t *testing.T) {
	const size = 1 << 20
	path := filepath.Join(t.TempDir(), "data")
	mf, err := OpenMmapFile(path, os.O_CREATE|os.O_RDWR, size)
	require.ErrorIs(t, err, NewFile)
	defer func() { require.NoError(t, mf.Close(-1)) }()

	copy(mf.Data, bytes.Repeat([]byte{0xAB}, size))
	t.Logf("before Sync: %d of %d bytes are valid", validDataLength(t, path), size)
	require.NoError(t, mf.Sync())
	require.EqualValues(t, size, validDataLength(t, path))
}

// The valid data length does not tell whether Sync also flushed the disk's cache:
// FlushViewOfFile alone moves it. That second step needs the file handle and the
// first does not, so with the handle closed only the second can fail.
func TestMmapFileSyncFlushesTheFileHandle(t *testing.T) {
	mf, err := OpenMmapFile(filepath.Join(t.TempDir(), "data"), os.O_CREATE|os.O_RDWR, 4096)
	require.ErrorIs(t, err, NewFile)
	defer func() { require.NoError(t, Munmap(mf.Data)) }()

	mf.Data[0] = 0xAB
	require.NoError(t, mf.Fd.Close())
	require.NoError(t, Msync(mf.Data))
	require.ErrorIs(t, mf.Sync(), os.ErrClosed)
}

func TestMmapFileSyncReadOnlyAndEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data")
	require.NoError(t, os.WriteFile(path, []byte("content"), 0600))

	mf, err := OpenMmapFile(path, os.O_RDONLY, 0)
	require.NoError(t, err)
	require.NoError(t, mf.Sync())
	require.NoError(t, mf.Close(-1))

	require.NoError(t, Msync(nil))
}

func TestMsyncReportsAFailedFlush(t *testing.T) {
	// Not the address of a view.
	require.ErrorIs(t, Msync(make([]byte, 4096)), syscall.Errno(windows.ERROR_INVALID_ADDRESS))
}
