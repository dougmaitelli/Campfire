//go:build !production

// Package devmock runs the isolated interactive development panel.
package devmock

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"campfire/internal/campfire/app"
	"campfire/internal/campfire/cli"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/service"
	"campfire/internal/devfixture"
	mockintegrations "campfire/internal/devmock/integrations"
	"campfire/internal/devspark"
	"campfire/internal/shared/settings"
)

// Keep all startup extensions compile-checked, not just the minimal dispatcher.
var (
	_ app.Runtime                = (*devspark.Runtime)(nil)
	_ cli.EmberUpdateFetcher     = (*devspark.Runtime)(nil)
	_ cli.SparkVersionFetcher    = (*devspark.Runtime)(nil)
	_ cli.GameIntegrationStarter = (*devspark.Runtime)(nil)
)

// Run runs an isolated, loopback-only development panel with simulated Sparks.
func Run(ctx context.Context, args []string) error {
	return run(ctx, args, "data/mock", cli.RunWithOptions)
}

// The application owns its state and composition; tests can run this same path
// with disposable state and an isolated HTTP transport around the real panel.
func run(ctx context.Context, args []string, directory string, start func(context.Context, []string, cli.StartupOptions) error) error {
	reset := len(args) == 1 && args[0] == "reset"
	demo := len(args) == 1 && args[0] == "demo"

	if demo {
		temp, err := os.MkdirTemp("", "campfire-demo-")
		if err != nil {
			return err
		}
		defer func() {
			if err := devfixture.RemoveWorldDirectory(temp); err != nil {
				slog.Warn("Could not remove demo directory", "error", err)
			}
		}()

		directory = temp
	} else if !reset && len(args) != 0 {
		return errors.New("usage: campfire-mock [reset|demo]; demo uses temporary storage, otherwise state is stored in data/mock")
	} else if !reset {
		if err := os.MkdirAll(directory, 0700); err != nil {
			return err
		}
	}

	// Acquire before the CLI opens or migrates panel.db and keep it until
	// start returns, after both the Spark workers and database have closed.
	world, err := devfixture.LockDirectory(directory, false)
	if err != nil {
		if reset && errors.Is(err, os.ErrNotExist) {
			return nil
		}

		return err
	}
	defer world.Close()

	if reset {
		return devfixture.RemoveWorldDirectory(world.Path())
	}

	// A developer's production settings must never reach this disposable panel.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "CAMPFIRE_") {
			if err := os.Unsetenv(key); err != nil {
				return err
			}
		}
	}

	discord := mockintegrations.NewDiscord()
	defer discord.Close()

	listen, panelURL := "127.0.0.1:8080", "http://127.0.0.1:8081"
	if demo {
		// Caddy owns port 8080 in the demo container; Vite owns 8081 in development.
		listen, panelURL = "127.0.0.1:8081", "http://localhost:8080"
	}

	return start(ctx, []string{"--" + settings.CampfireListen.FlagName, listen, "--" + settings.CampfireDatabase.FlagName, filepath.Join(directory, "panel.db"), "--" + settings.CampfireData.FlagName, directory, "--" + settings.CampfireAgentListen.FlagName, ""}, cli.StartupOptions{Discord: discord.Client(), WrapHandler: discord.WrapHandler, Initialize: func(ctx context.Context, db *database.Database, auth *service.AuthService) (app.Runtime, error) {
		if err := discord.BeginSession(ctx, db.ORM()); err != nil {
			return nil, err
		}

		runtime, err := openWorld(ctx, db.ORM(), auth, world)

		seedExamples := err == nil && !runtime.PreservedInventory()
		// The developer job examples deliberately keep Survival and Creative
		// locked until cancelled. Trial users need to operate them immediately.
		if err == nil && !demo {
			err = runtime.EnableJobExamples(ctx)
		}

		if seedExamples && err == nil {
			err = seedIntegrationExample(ctx, db.ORM(), discord, filepath.Join(directory, "integration-secrets"))
		}

		if seedExamples && err == nil {
			err = seedMFAExamples(ctx, db.ORM(), auth, directory)
		}

		if err == nil {
			slog.Info("MOCK MODE: in-process Spark; no Docker or remote infrastructure connections", "database", filepath.Join(directory, "panel.db"))

			slog.Info("Initial mock username: " + Username)
			slog.Info("Initial mock password: " + Password)

			discord.LogSetup(panelURL)
			slog.Info("Mock panel: " + panelURL)
		}

		if err != nil && runtime != nil {
			runtime.Close()
		}

		return runtime, err
	}})
}
