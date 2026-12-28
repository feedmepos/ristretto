//go:build windows
// +build windows

/*
 * SPDX-FileCopyrightText: © Hypermode Inc. <hello@hypermode.com>
 * SPDX-License-Identifier: Apache-2.0
 */

package z

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

func mmap(fd *os.File, write bool, size int64) ([]byte, error) {
	protect := syscall.PAGE_READONLY
	access := syscall.FILE_MAP_READ

	if write {
		protect = syscall.PAGE_READWRITE
		access = syscall.FILE_MAP_WRITE
	}
	fi, err := fd.Stat()
	if err != nil {
		return nil, err
	}

	// In windows, we cannot mmap a file more than it's actual size.
	// So truncate the file to the size of the mmap.
	if fi.Size() < size {
		if err := fd.Truncate(size); err != nil {
			return nil, fmt.Errorf("truncate: %s", err)
		}
	}

	// Open a file mapping handle.
	sizelo := uint32(size >> 32)
	sizehi := uint32(size) & 0xffffffff

	handler, err := syscall.CreateFileMapping(syscall.Handle(fd.Fd()), nil,
		uint32(protect), sizelo, sizehi, nil)
	if err != nil {
		return nil, os.NewSyscallError("CreateFileMapping", err)
	}

	// Create the memory map.
	addr, err := syscall.MapViewOfFile(handler, uint32(access), 0, 0, uintptr(size))
	if addr == 0 {
		return nil, os.NewSyscallError("MapViewOfFile", err)
	}

	// Close mapping handle.
	if err := syscall.CloseHandle(syscall.Handle(handler)); err != nil {
		return nil, os.NewSyscallError("CloseHandle", err)
	}

	// Slice memory layout
	// Copied this snippet from golang/sys package
	var sl = struct {
		addr uintptr
		len  int
		cap  int
	}{addr, int(size), int(size)}

	// Use unsafe to turn sl into a []byte.
	data := *(*[]byte)(unsafe.Pointer(&sl))

	return data, nil
}

func munmap(b []byte) error {
	return syscall.UnmapViewOfFile(uintptr(unsafe.Pointer(&b[0])))
}

func madvise(b []byte, readahead bool) error {
	// Do Nothing. We don’t care about this setting on Windows
	return nil
}

// flushRetries and flushRetryDelay bound how long msync waits for a view that
// Windows is writing out itself at the same moment.
const (
	flushRetries    = 100
	flushRetryDelay = 10 * time.Millisecond

	errorLockViolation = syscall.Errno(33) // ERROR_LOCK_VIOLATION
)

// msync starts writing the dirty pages of the view to the file. On Windows that
// does not include the disk's own cache or the file's metadata, and there is no
// way to ask for those from an address alone: only MmapFile.Sync, which has the
// file handle, makes the data durable.
func msync(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	for attempt := 0; ; attempt++ {
		err := syscall.FlushViewOfFile(uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
		if err == nil {
			return nil
		}
		// The memory manager can be writing the same pages; the call then fails
		// without anything being wrong with the file.
		if err != errorLockViolation || attempt >= flushRetries {
			return os.NewSyscallError("FlushViewOfFile", err)
		}
		time.Sleep(flushRetryDelay)
	}
}

// flushFile writes everything the system still holds for the file, data and
// metadata, to the disk (FlushFileBuffers).
func flushFile(fd *os.File) error {
	if fd == nil {
		return nil
	}
	err := fd.Sync()
	if errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		// The handle is read-only. So is every view of it, which leaves nothing
		// to flush.
		return nil
	}
	return err
}
