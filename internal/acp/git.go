package acp

import "github.com/syntrofic/hermes-agent-go/internal/gitprobe"

func localGitMeta(cwd string) (branch, root string) { return gitprobe.LocalMeta(cwd) }
