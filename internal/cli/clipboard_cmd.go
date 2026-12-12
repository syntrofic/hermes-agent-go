package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/clipboard"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() { Register("clipboard image", cmdClipboardImage) }

func cmdClipboardImage(c *Ctx) int {
	code, res := clipboard.Extract(strArg(c, "out"))
	if boolArg(c, "json") {
		obj := pyval.NewMap()
		obj.Set("ok", res.OK)
		if res.OK {
			obj.Set("path", res.Path)
			obj.Set("mime", res.MIME)
			obj.Set("bytes", res.Bytes)
		} else {
			obj.Set("reason", res.Reason)
			if len(res.Tools) > 0 {
				names := make([]any, len(res.Tools))
				for i, name := range res.Tools {
					names[i] = name
				}
				obj.Set("tools", names)
			}
			obj.Set("message", res.Message)
		}
		fmt.Fprintln(c.Stdout, pyval.JSONDumps(obj))
	} else if res.OK {
		fmt.Fprintln(c.Stdout, res.Path)
	} else {
		fmt.Fprintln(c.Stderr, res.Message)
	}
	return code
}
