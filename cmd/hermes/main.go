package main

import (
	"os"

	"github.com/syntrofic/hermes-agent-go/internal/cli"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/tuigateway"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "__hermes_cli_exec__" {
		os.Exit(tuigateway.ExecuteCLIHelper(os.Args[2:]))
	}
	gatewayattach.UseProcessLauncher()
	os.Exit(cli.Main(os.Args[1:]))
}
