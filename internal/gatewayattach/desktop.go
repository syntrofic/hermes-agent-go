package gatewayattach

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"slices"
)

// Desktop v0.23.6 embeds one short ticket bridge literal in
// apps/desktop/electron/local-gateway-python.ts. Recognize only that exact
// invocation. No script, Python interpreter or arbitrary expression runs.
func IsDesktopBridge(argv []string) bool {
	return len(argv) == 4 && argv[0] == "-P" && argv[1] == "-u" && argv[2] == "-c" && fmt.Sprintf("%x", sha256.Sum256([]byte(argv[3]))) == "b581b5c7baed8242d3268a29eef4bcab55970693a0fdf00c261a33d0294f9d01"
}

func DesktopBridge(in io.Reader, out io.Writer) int {
	r := bufio.NewReaderSize(in, 65537)
	enc := json.NewEncoder(out)
	for {
		line, err := r.ReadSlice('\n')
		if err != nil || len(line) > 65536 {
			return 0
		}
		var req struct {
			ID       any    `json:"id"`
			Purpose  string `json:"purpose"`
			Endpoint struct {
				Profile  string `json:"profile_id"`
				Instance string `json:"instance_id"`
				Protocol int    `json:"runtime_protocol"`
				Control  string `json:"control_home"`
			} `json:"endpoint"`
		}
		d := json.NewDecoder(bytes.NewReader(line))
		d.UseNumber()
		if err := d.Decode(&req); err != nil || d.Decode(new(any)) != io.EOF {
			return 1
		}
		reply := map[string]any{"id": req.ID, "error": "ticket_failed"}
		ep := req.Endpoint
		dir, err := canonicalHome(ep.Profile)
		if err == nil && dir == ep.Profile && ep.Protocol == 1 && ep.Instance != "" && slices.Contains(ticketPurposes, req.Purpose) && privateNode(dir, "directory", true) == nil {
			scope := ""
			if req.Purpose == "interactive" {
				scope = "host"
			}
			endpoint := &Endpoint{ProfileID: dir, InstanceID: ep.Instance, RuntimeProtocol: 1, ControlHome: ep.Control}
			if ticket, err := MintTicket(dir, endpoint, req.Purpose, scope); err == nil {
				delete(reply, "error")
				reply["ticket"] = ticket
			}
		}
		if err := enc.Encode(reply); err != nil {
			return 1
		}
	}
}
