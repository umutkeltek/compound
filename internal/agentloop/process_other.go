//go:build !linux

package agentloop

import "syscall"

func signalForeground(group int, signal syscall.Signal) {
	_ = syscall.Kill(-group, signal)
}
