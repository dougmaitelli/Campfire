//go:build e2e && !production

package main

import (
	"context"
	"fmt"
	"sync"
	"time"

	"campfire/internal/campfire/service"
	"campfire/internal/devspark"
	"campfire/internal/shared/model"
)

// Only the recording publishes an example game session for the newly created server.
type launchProfile struct {
	remote    *devspark.Runtime
	games     *service.GameIntegrationService
	mu        sync.Mutex
	announced map[string]bool
}

func (profile *launchProfile) configure(opts *devspark.Options) {
	opts.InstallLines = []string{
		"Preparing the server directory",
		"Downloading Paper server JAR",
		"Verifying paper.jar SHA-256 checksum",
		"Writing server.properties",
		"Installation complete",
	}
	opts.InstallInterval = 2 * time.Second
	opts.InstalledFiles = launchInstalledFiles
	opts.StartLogs = launchStartLogs
	opts.OnRunningSample = profile.publish
}

func launchPort(config model.RuntimeConfiguration) int {
	if config.ServerPort != nil && *config.ServerPort != 0 {
		return *config.ServerPort
	}

	return 25565
}

func launchInstalledFiles(config model.RuntimeConfiguration) map[string]string {
	// Inert game files for the simulated Spark; no game code is executed.
	return map[string]string{
		"paper.jar":         "PK\x03\x04\x00Campfire mock JAR\x00",
		"world/level.dat":   "\x1f\x8b\x08\x00Campfire mock world data\x00",
		"server.properties": fmt.Sprintf("motd=A Minecraft Server\nserver-port=%d\nmax-players=%s\n", launchPort(config), config.Variables["MAX_PLAYERS"]),
		"eula.txt":          fmt.Sprintf("eula=%s\n", config.Variables["ACCEPT_EULA"]),
		"ops.json":          "[]\n",
		"whitelist.json":    "[]\n",
		"plugins/":          "",
		"logs/latest.log":   "",
	}
}

func launchStartLogs(config model.RuntimeConfiguration) string {
	return fmt.Sprintf("[Server thread/INFO]: Starting Paper server on *:%d\n", launchPort(config)) +
		"[Server thread/INFO]: Preparing level \"world\"\n" +
		"[Server thread/INFO]: Done (3.425s)! For help, type \"help\"\n" +
		"[Server thread/INFO]: Alex joined the game\n" +
		"[Server thread/INFO]: Sam joined the game\n" +
		"[Server thread/INFO]: Morgan joined the game\n"
}

func (profile *launchProfile) publish(ctx context.Context, sparkID, id string) error {
	profile.mu.Lock()
	defer profile.mu.Unlock()

	publish := func(p model.GamePublication) error {
		p.Version = 1
		return profile.remote.PublishGame(ctx, sparkID, id, p, profile.games.Receive)
	}

	if !profile.announced[id] {
		registration := model.GameRegistration{
			Revision:        1,
			StateFields:     model.GameFieldLabels{"world": "World", "online_players": "Online players", "tick_rate": "Tick rate (TPS)"},
			SecondaryFields: []string{"field.online_players", "field.tick_rate"},
			EventFields:     map[string]model.GameFieldLabels{"player.joined": {"player": "Player name"}},
		}
		if err := publish(model.GamePublication{Registration: &registration}); err != nil {
			return err
		}

		event := model.GameEvent{ID: "launch-joined", Type: "player.joined", OccurredAt: time.Now(), Title: "Alex joined the server", Data: map[string]any{"player": "Alex"}}
		if err := publish(model.GamePublication{Event: &event}); err != nil {
			return err
		}

		profile.announced[id] = true
		// Returning this first running sample opens the panel's lifecycle gate.
		return nil
	}

	players := []any{"Alex", "Sam", "Morgan"}
	state := model.GameState{
		Players:  new(len(players)),
		Capacity: new(20),
		Fields:   map[string]any{"world": "Overworld", "online_players": players, "tick_rate": 20.0},
	}

	return publish(model.GamePublication{State: &state})
}
