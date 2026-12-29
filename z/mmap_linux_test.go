/*
 * SPDX-FileCopyrightText: © Hypermode Inc. <hello@hypermode.com>
 * SPDX-License-Identifier: Apache-2.0
 */
package z

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// requireNotRecorded checks that golang.org/x/sys/unix keeps no pointer to the mapping: unix.Munmap
// refuses a slice that it has not recorded, and unmaps one that it has.
func requireNotRecorded(t *testing.T, data []byte) {
	t.Helper()
	require.ErrorIs(t, unix.Munmap(data), unix.EINVAL, "unix.Mmap still points to this mapping")
}

func TestMmapFileIsNotRecordedByUnixPackage(t *testing.T) {
	m, err := OpenMmapFile(filepath.Join(t.TempDir(), "f"), os.O_RDWR|os.O_CREATE, 1<<20)
	require.ErrorIs(t, err, NewFile)
	requireNotRecorded(t, m.Data)

	for _, size := range []int64{4 << 20, 1 << 16, 12345} {
		require.NoError(t, m.Truncate(size))
		require.Len(t, m.Data, int(size))
		m.Data[size-1] = 1 // The mapping is usable up to its end.
		requireNotRecorded(t, m.Data)
	}
	require.NoError(t, m.Close(-1))
}

func TestMmapRejectsInvalidSize(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "f"))
	require.NoError(t, err)
	defer f.Close()
	for _, size := range []int64{0, -1} {
		_, err := Mmap(f, true, size)
		require.ErrorIs(t, err, unix.EINVAL)
	}
}

// TestGoHeapReusesUnmappedRange maps and unmaps files, and then lets the Go heap grow into the
// address ranges that became free. In a 32-bit process the heap gets those ranges quickly. A pointer
// that is left behind then ends the process: "found bad pointer in Go heap".
func TestGoHeapReusesUnmappedRange(t *testing.T) {
	const env = "RISTRETTO_TEST_REUSE_UNMAPPED_RANGE"
	if os.Getenv(env) != "" {
		reuseUnmappedRange(t)
		return
	}
	if strconv.IntSize != 32 {
		t.Skip("a 64-bit heap does not get to these addresses in a test")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestGoHeapReusesUnmappedRange$")
	cmd.Env = append(os.Environ(), env+"=1")
	out, err := cmd.CombinedOutput()
	if len(out) > 2000 {
		out = out[:2000]
	}
	require.NoError(t, err, string(out))
}

func reuseUnmappedRange(t *testing.T) {
	const (
		arena  = 4 << 20 // The Go heap of a 32-bit process grows in blocks of this size.
		mapped = 8 * arena
	)
	// The next mapping goes directly below the previous one or, under some emulators, directly above
	// it. Leave one that starts and ends at an arena boundary, so that the files end at one either way.
	anchor, err := unix.MmapPtr(-1, 0, nil, 3*arena, unix.PROT_NONE, unix.MAP_PRIVATE|unix.MAP_ANON)
	require.NoError(t, err)
	unaligned := (arena - uintptr(anchor)%arena) % arena
	if unaligned > 0 {
		require.NoError(t, unix.MunmapPtr(anchor, unaligned))
	}
	require.NoError(t, unix.MunmapPtr(unsafe.Add(anchor, unaligned+2*arena), arena-unaligned))

	dir := t.TempDir()
	var files []*MmapFile
	var ends []uintptr
	for i := 0; i < 8; i++ {
		m, err := OpenMmapFile(filepath.Join(dir, strconv.Itoa(i)), os.O_RDWR|os.O_CREATE, mapped)
		require.ErrorIs(t, err, NewFile)
		files = append(files, m)
		if end := addr(m.Data) + mapped; end%arena == 0 {
			ends = append(ends, end)
		}
	}
	require.NotEmpty(t, ends, "no mapping ends at an arena boundary, so this tests nothing")
	// Take all other address space, so that the heap can only grow into what the files give back.
	for size := uintptr(16 * arena); size >= arena; {
		if _, err := unix.MmapPtr(-1, 0, nil, size, unix.PROT_NONE,
			unix.MAP_PRIVATE|unix.MAP_ANON|unix.MAP_NORESERVE); err != nil {
			size /= 2
		}
	}
	for _, m := range files {
		require.NoError(t, m.Close(0))
	}

	// Grow the heap over the end of a former mapping. A 32-bit process reserves several hundred MiB
	// for its heap at the start and leaves that range only after it is full. The memory is never
	// touched, so it costs address space only. Each object leaves the last bytes of its arena unused, and the
	// garbage collector accepts no pointer to those.
	debug.SetGCPercent(-1)
	covered := false
	var heap [][]byte
	for i := 0; i < 1024 && !covered; i++ {
		b := make([]byte, arena-64)
		heap = append(heap, b)
		for _, end := range ends {
			covered = covered || addr(b)+arena == end
		}
	}
	require.True(t, covered, "the heap did not grow into an unmapped range, so this tests nothing")
	runtime.GC()
	runtime.KeepAlive(heap)
	runtime.KeepAlive(files)
}
