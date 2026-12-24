//go:build !production

package devspark

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"campfire/internal/campfire/agents/rpc"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/service"
	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

type gameSession struct {
	id         string
	spark      string
	run        <-chan struct{}
	step       int
	players    int
	paused     bool
	registered bool
	next       time.Time
	last       *model.GameEvent
}

// StartGameIntegrations connects mock publishers to the real ingestion services.
// Its returned closer waits for the worker before the database is closed.
func (r *Runtime) StartGameIntegrations(ctx context.Context, games *service.GameIntegrationService) func() {
	r.gameMu.Lock()
	r.games = games
	r.gameSessions = make(map[string]*gameSession)
	r.gameMu.Unlock()

	ctx, cancel := context.WithCancel(ctx)

	done := make(chan struct{})
	go func() {
		defer close(done)

		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()

		for {
			if err := r.gameTick(ctx, time.Now()); err != nil && ctx.Err() == nil {
				slog.Warn("Mock game publication", "error", err)
			}

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	return func() { cancel(); <-done }
}

// gameTick accepts an explicit clock so functional tests never need to sleep.
func (r *Runtime) gameTick(ctx context.Context, now time.Time) error {
	type placement struct{ ID, SparkID string }

	var servers []placement
	if err := r.db.WithContext(ctx).Model(&database.Server{}).Select("id", "spark_id").Where("game_integration = ?", true).Scan(&servers).Error; err != nil {
		return err
	}

	var failures []error

	placements := make(map[string]string, len(servers))
	for _, server := range servers {
		// A disconnected node or refused status poll tells us nothing about
		// whether the game process (and its publisher) is still running.
		placements[server.ID] = server.SparkID
		if !r.Connected(server.SparkID) {
			continue
		}

		if err := r.pollGame(ctx, server.SparkID, server.ID, now); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", server.ID, err))
		}
	}

	r.gameMu.Lock()
	for id, session := range r.gameSessions {
		if session.spark == placements[id] {
			select {
			case <-session.run:
			default:
				continue
			}
		}

		delete(r.gameSessions, id)
	}
	r.gameMu.Unlock()

	return errors.Join(failures...)
}

func (r *Runtime) pollGame(ctx context.Context, spark, server string, now time.Time) error {
	n, ctx, done, err := r.connect(ctx, spark)
	if err != nil {
		return err
	}
	defer done()

	response, err := n.command(ctx, protocol.Command{Name: protocol.ServerAction, Runtime: &model.RuntimeRequest{ServerID: server, Action: model.ServerActionStatus}})

	status, err := rpc.Status(response, err, server)
	if err != nil || status.State != model.RuntimeStateRunning {
		return err
	}

	r.gameMu.Lock()
	defer r.gameMu.Unlock()

	run := n.host.gameRun(server)
	if run == nil {
		return nil // The process exited after the status sample.
	}

	session := r.gameSession(spark, server, run)
	if session.paused {
		return nil
	}

	if !session.registered {
		registration := &model.GameRegistration{
			Revision:        3,
			SecondaryFields: []string{"field.world", "field.tick_rate"},
			StateFields:     model.GameFieldLabels{"game_mode": "Game mode", "world": "World", "tick_rate": "Tick rate (TPS)"},
			EventFields: map[string]model.GameFieldLabels{
				"game.announcement": {"game": "Game"},
				"player.joined":     {"player": "Player name", "state": "Connection state"},
				"player.left":       {"player": "Player name"},
			},
		}
		if err := r.receiveGame(ctx, spark, server, model.GamePublication{Version: 1, Registration: registration}); err != nil {
			return err
		}

		session.registered = true
	}

	if !now.Before(session.next) {
		if session.last == nil || session.last.ID != fmt.Sprintf("%s-%d", session.id, session.step) {
			event := model.GameEvent{ID: fmt.Sprintf("%s-%d", session.id, session.step), OccurredAt: now.UTC()}
			switch session.step % 4 {
			case 0:
				event.Type, event.Title = "game.announcement", "Mock game integration connected"
			case 1:
				event.Type, event.Title = "player.joined", "Alex joined the mock server"
				event.Data = map[string]any{"player": "Alex"}
			case 2:
				event.Type, event.Title = "game.announcement", "Welcome to the mock server"
			case 3:
				event.Type, event.Title = "player.left", "Alex left the mock server"
				event.Data = map[string]any{"player": "Alex"}
			}

			session.last = &event
		}

		if err := r.receiveGame(ctx, spark, server, model.GamePublication{Version: 1, Event: session.last}); err != nil {
			return err
		}

		if session.step%4 == 2 && r.games.Media != nil {
			for _, sample := range []struct {
				id, name, contentType string
				bytes                 func() ([]byte, error)
			}{
				{"screenshot", "mock-world.png", "image/png", devfixture.GameScreenshot},
				{"clip", "mock-clip.webm", "video/webm", devfixture.GameClip},
			} {
				data, err := sample.bytes()
				if err != nil {
					return err
				}

				media := model.GameMedia{ID: sample.id, Name: sample.name, ContentType: sample.contentType}
				if err := r.games.Media.Receive(ctx, spark, server, session.last.ID, media, bytes.NewReader(data)); err != nil {
					return err
				}
			}
		}

		if phase := session.step % 4; phase == 1 || phase == 2 {
			session.players = 1
		} else {
			session.players = 0
		}

		session.step++
		session.next = now.Add(15 * time.Second)
	}

	state := &model.GameState{Players: new(session.players), Capacity: new(20), Fields: map[string]any{"world": "Overworld", "tick_rate": 20.0}}
	if session.players == 0 {
		state.Fields["game_mode"] = "Survival"
	}

	return r.receiveGame(ctx, spark, server, model.GamePublication{Version: 1, State: state})
}

func (r *Runtime) gameSession(spark, id string, run <-chan struct{}) *gameSession {
	if r.gameSessions == nil {
		r.gameSessions = make(map[string]*gameSession)
	}

	if session := r.gameSessions[id]; session == nil || session.run != run {
		r.gameSessions[id] = &gameSession{id: "mock-" + rand.Text(), spark: spark, run: run}
	}

	return r.gameSessions[id]
}

func (r *Runtime) receiveGame(ctx context.Context, spark, server string, publication model.GamePublication) error {
	return r.PublishGame(ctx, spark, server, publication, r.games.Receive)
}

// Console controls belong to the example game, not to the Spark state machine.
func (r *Runtime) gameCommand(ctx context.Context, spark, server, command string, run <-chan struct{}) error {
	r.gameMu.Lock()
	defer r.gameMu.Unlock()

	if r.games == nil {
		return nil
	}

	select {
	case <-run:
		return nil // Input was delivered to a process that has since exited.
	default:
	}

	session := r.gameSession(spark, server, run)

	switch strings.TrimPrefix(command, "mock-game ") {
	case "pause":
		session.paused = true
	case "resume":
		session.paused = false
	case "next":
		session.next = time.Time{}
	case "replay":
		if session.last != nil {
			return r.receiveGame(ctx, spark, server, model.GamePublication{Version: 1, Event: session.last})
		}
	default:
		return errors.New("mock-game expects pause, resume, next, or replay")
	}

	return nil
}
