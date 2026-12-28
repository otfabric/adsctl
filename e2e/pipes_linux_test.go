// SPDX-License-Identifier: MIT

package e2e

import "golang.org/x/sys/unix"

// inQueue asks how many bytes wait to be read.
const inQueue = unix.TIOCINQ
