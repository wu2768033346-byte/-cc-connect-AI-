package main

import (
	"fmt"
	"os"
)

var (
	version   = "dev"
	commit    = "none"
	buildTime = "unknown"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(ExitArgError)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "start":
		os.Exit(runStart(args))
	case "claude":
		os.Exit(runClaude(args))
	case "list":
		os.Exit(runList(args))
	case "projects":
		os.Exit(runProjects(args))
	case "attach":
		os.Exit(runAttach(args))
	case "stop":
		os.Exit(runStop(args))
	case "resume":
		os.Exit(runResume(args))
	case "status":
		os.Exit(runStatus(args))
	case "version":
		fmt.Printf("ccw %s\ncommit: %s\nbuilt: %s\n", version, commit, buildTime)
		os.Exit(ExitOK)
	case "watch":
		// Legacy read-only watch command preserved
		os.Exit(runWatchLegacy(args))
	case "help", "-h", "--help":
		printUsage()
		os.Exit(ExitOK)
	default:
		fmt.Fprintf(os.Stderr, "ccw: unknown command %q\n", cmd)
		fmt.Fprintf(os.Stderr, "Run 'ccw help' for usage.\n")
		os.Exit(ExitArgError)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `ccw — terminal frontend for cc-connect daemon

Usage:
  ccw claude   [--project <id>] [--prompt <text>]    一键启动 Claude Code 会话
  ccw start    [--agent claude|codex] [--project <name>] [--work-dir <path>]
  ccw list     [--project <name>] [--status <filter>] [--json]
  ccw projects [--json]
  ccw attach   <session-id> [--read-only]
  ccw stop     <session-id>
  ccw resume   <legacy-session-id> [--agent claude|codex] [--project <name>]
  ccw status   [session-id]
  ccw watch    --url <ws-url> --project <name> --session <id>   (legacy read-only)
  ccw version
  ccw help

Environment:
  CCW_GATEWAY_URL    Gateway base URL (default: http://127.0.0.1:19082)
  CCW_GATEWAY_TOKEN  Gateway authentication token

Examples:
  ccw start --agent claude
  ccw list
  ccw attach abc123
  ccw stop abc123
`)
}
