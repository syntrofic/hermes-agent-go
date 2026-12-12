package tools

import (
	"context"
	"fmt"
	"net"
	"net/http"
)

// Resolve once per connection and dial the exact checked address. Do not
// forward a caller-supplied media URL through ambient proxy settings.
func publicMediaTransport() *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if isBlockedIP(ip.IP) || isAlwaysBlockedIP(ip.IP) {
				return nil, fmt.Errorf("private address refused")
			}
		}
		var dial net.Dialer
		for _, ip := range ips {
			conn, e := dial.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if e == nil {
				return conn, nil
			}
			err = e
		}
		if err == nil {
			err = fmt.Errorf("no addresses for host")
		}
		return nil, err
	}}
}
