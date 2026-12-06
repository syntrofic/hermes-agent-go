//go:build !windows

package gatewayattach

func windowsServiceSession() bool { return false }

func clientCodeSHA() any { return nil }
