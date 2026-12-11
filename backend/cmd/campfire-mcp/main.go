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
	allowPower := flag.Bool("allow-power", false, "offer server start, stop, and restart tools using the token's permissions")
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
	if err := mcp.NewServer(panel, *allowPower).Run(context.Background(), &sdk.StdioTransport{}); err != nil {
		slog.Error("Campfire MCP stopped", "error", err)
		os.Exit(1)
	}
}
