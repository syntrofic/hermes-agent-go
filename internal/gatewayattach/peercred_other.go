//go:build !linux && !darwin

package gatewayattach

import "errors"

func getPeerCred(fd int) (uid, pid int, err error) {
	return 0, 0, errors.New("peer credentials unavailable")
}
