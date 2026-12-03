// argparse-dump is a development tool for differential testing against the
// original Python parser: it reads JSON arrays of argv from stdin (one per line)
// and prints {"code","stdout","stderr","ns"} per line.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"

	"github.com/syntrofic/hermes-agent-go/internal/cli"
)

func main() {
	root, err := cli.Root()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	enc := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var argv []string
		if err := json.Unmarshal(sc.Bytes(), &argv); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		ns, ee := root.Parse(argv)
		out := map[string]any{"code": 0, "stdout": "", "stderr": "", "ns": nil}
		if ee != nil {
			out["code"], out["stdout"], out["stderr"] = ee.Code, ee.Stdout, ee.Stderr
		} else {
			out["ns"] = ns
		}
		enc.SetEscapeHTML(false)
		enc.Encode(out)
	}
}
