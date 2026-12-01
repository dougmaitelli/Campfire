// Spark is the remote node agent executable.
package main

import (
	"campfire/internal/spark/agent"
	"campfire/internal/spark/cli"
	"context"
	"log/slog"
	"os"
)

func main() {
	slog.SetDefault(slog.New(slog.NewMultiHandler(slog.NewTextHandler(os.Stderr, nil), agent.DiagnosticLogHandler())))

	if err := cli.Run(context.Background(), os.Args[1:]); err != nil {
		slog.Error("Spark stopped", "error", err)
		os.Exit(1)
	}
}
