package main

import (
	"os"

	"github.com/syntrofic/hermes-agent-go/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
