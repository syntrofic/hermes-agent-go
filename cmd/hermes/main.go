package main

import (
	"os"

	"github.com/syntrofic/hermes-agent-go/internal/cli"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
)

func main() {
	gatewayattach.UseProcessLauncher()
	os.Exit(cli.Main(os.Args[1:]))
}
