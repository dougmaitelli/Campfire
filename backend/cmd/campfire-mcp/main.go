// Campfire-mcp serves Campfire tools over a local client's standard streams.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"

	"campfire/internal/mcp"
	"campfire/internal/shared/cliutil"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	var opts mcp.Options
	flag.BoolVar(&opts.Power, "allow-power", false, "offer server start, stop, and restart")
	flag.BoolVar(&opts.Console, "allow-console", false, "expose recent console output, which may contain sensitive text")
	flag.BoolVar(&opts.CreateServer, "allow-create-server", false, "offer server creation")
	flag.BoolVar(&opts.CreateSchedule, "allow-create-schedule", false, "offer schedule creation for enabled power or backup actions")
	flag.BoolVar(&opts.CreateBackup, "allow-create-backup", false, "offer backup creation")

	version := flag.Bool("version", false, "print release version and exit")

	flag.Parse()

	if flag.NArg() != 0 {
		slog.Error("unexpected positional arguments; configure CAMPFIRE_URL and CAMPFIRE_TOKEN in the environment")
		os.Exit(2)
	}

	if *version {
		if err := cliutil.PrintVersion("Campfire MCP"); err != nil {
			slog.Error("printing version", "error", err)
			os.Exit(1)
		}

		return
	}

	panel, err := mcp.NewPanel(os.Getenv("CAMPFIRE_URL"), os.Getenv("CAMPFIRE_TOKEN"))
	if err != nil {
		slog.Error("configuring Campfire MCP", "error", err)
		os.Exit(1)
	}

	// EOF closes a healthy stdio session. Leave signals at their OS defaults so a
	// client that stops draining stdout cannot block process termination.
	if err := mcp.NewServer(panel, opts).Run(context.Background(), &sdk.StdioTransport{}); err != nil {
		slog.Error("Campfire MCP stopped", "error", err)
		os.Exit(1)
	}
}
