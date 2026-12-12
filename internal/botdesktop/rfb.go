package botdesktop

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// RFBClientFilter decodes complete client packets across WebSocket frames.
// A renderer is never trusted to enforce view-only mode. Only the lease
// holder can send input, resize the desktop or supply clipboard data.
type RFBClientFilter struct {
	pending   []byte
	handshake int
	allow     func() bool
}

func NewFilter(allowed func() bool) *RFBClientFilter { return &RFBClientFilter{allow: allowed} }

func (f *RFBClientFilter) Feed(p []byte) ([]byte, error) {
	if len(f.pending)+len(p) > 2<<20 {
		return nil, errors.New("oversized RFB frame")
	}
	f.pending = append(f.pending, p...)
	var out bytes.Buffer
	if f.handshake < 14 {
		n := min(14-f.handshake, len(f.pending))
		for _, b := range f.pending[:n] {
			// The framing below assumes the launcher's RFB 3.8 handshake
			// with a one-byte security selection. Reject unframed variants.
			if f.handshake < 13 && b != "RFB 003.008\n\x01"[f.handshake] {
				return nil, errors.New("unexpected RFB handshake")
			}
			if f.handshake == 13 {
				b = 1
			} // ClientInit must not disconnect other viewers.
			out.WriteByte(b)
			f.handshake++
		}
		f.pending = f.pending[n:]
	}
	for len(f.pending) > 0 {
		size, err := rfbLength(f.pending)
		if err != nil {
			return nil, err
		}
		if size == 0 || size > len(f.pending) {
			break
		}
		forward := true
		switch f.pending[0] {
		case 4, 5, 6, 251, 255:
			forward = f.allow()
		}
		if forward {
			out.Write(f.pending[:size])
		}
		f.pending = f.pending[size:]
	}
	if len(f.pending) == 0 {
		f.pending = nil
	}
	return out.Bytes(), nil
}

func rfbLength(data []byte) (int, error) {
	switch data[0] {
	case 0:
		return 20, nil
	case 3, 150:
		return 10, nil
	case 4:
		return 8, nil
	case 5:
		return 6, nil
	case 255:
		return 12, nil
	case 2:
		if len(data) < 4 {
			return 0, nil
		}
		return 4 + int(binary.BigEndian.Uint16(data[2:]))*4, nil
	case 6:
		if len(data) < 8 {
			return 0, nil
		}
		n := int64(int32(binary.BigEndian.Uint32(data[4:])))
		if n < 0 {
			n = -n
		}
		if n > 256<<10 {
			return 0, errors.New("clipboard message too large")
		}
		return 8 + int(n), nil
	case 248:
		if len(data) < 9 {
			return 0, nil
		}
		return 9 + int(data[8]), nil
	case 251:
		if len(data) < 8 {
			return 0, nil
		}
		return 8 + 16*int(data[6]), nil
	default:
		return 0, fmt.Errorf("unknown RFB client message %d", data[0])
	}
}
