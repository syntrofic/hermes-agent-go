//go:build windows

package gatewayattach

func windowsServiceSession() bool {
	// Full elevated session-0 detection lands with Windows gateway support.
	return false
}

func clientCodeSHA() any { return nil }
