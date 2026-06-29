package main

import (
	"errors"
	"flag"
	"os"
	"strings"
)

type config struct {
	URL       string
	Project   string
	Session   string
	Verbose   bool
	NoColor   bool
	NoReconn  bool
	OneTurn   bool   // exit cleanly after first turn.completed
	Token     string // only from env, never logged
}

func parseConfig(args []string) (*config, error) {
	fs := flag.NewFlagSet("ccw", flag.ContinueOnError)
	url := fs.String("url", "", "Gateway WebSocket URL (ws://host:port/ws)")
	project := fs.String("project", "", "Project name")
	session := fs.String("session", "", "Session ID")
	verbose := fs.Bool("verbose", false, "Verbose output")
	noColor := fs.Bool("no-color", false, "Disable ANSI colors")
	noReconn := fs.Bool("no-reconnect", false, "Disable auto-reconnect")
	oneTurn := fs.Bool("exit-after-turn-completed", false, "Exit cleanly after first turn.completed (for lab testing)")

	if len(args) < 1 {
		return nil, errors.New("missing command (try: ccw watch --help)")
	}
	if args[0] != "watch" {
		return nil, errors.New("ccw v1 is read-only. only 'ccw watch' is supported")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return nil, err
	}

	// Env overrides
	if *url == "" {
		*url = os.Getenv("CCW_GATEWAY_URL")
	}
	if *project == "" {
		*project = os.Getenv("CCW_PROJECT")
	}
	if *session == "" {
		*session = os.Getenv("CCW_SESSION")
	}

	if *url == "" || *project == "" || *session == "" {
		return nil, errors.New("--url, --project, --session are required (or set CCW_GATEWAY_URL, CCW_PROJECT, CCW_SESSION)")
	}

	// Token from env only
	token := os.Getenv("CCW_GATEWAY_TOKEN")
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("CCW_GATEWAY_TOKEN environment variable is required")
	}

	return &config{
		URL:      *url,
		Project:  *project,
		Session:  *session,
		Verbose:  *verbose,
		NoColor:  *noColor,
		NoReconn: *noReconn,
		OneTurn:  *oneTurn,
		Token:    token,
	}, nil
}
