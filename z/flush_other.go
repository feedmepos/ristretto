//go:build !windows

/*
 * SPDX-FileCopyrightText: © Hypermode Inc. <hello@hypermode.com>
 * SPDX-License-Identifier: Apache-2.0
 */

package z

import "os"

// flushFile has nothing left to do: msync(MS_SYNC) waits for the data itself.
func flushFile(*os.File) error { return nil }
