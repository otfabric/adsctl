// SPDX-License-Identifier: MIT

package e2e

// inQueue asks how many bytes wait to be read: FIONREAD of sys/filio.h,
// which golang.org/x/sys/unix does not have for macOS.
const inQueue = 0x4004667f
