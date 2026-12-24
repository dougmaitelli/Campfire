package service

import (
	"context"
	"errors"

	"campfire/internal/shared/model"
)

// ConsoleDispatcher streams output over the authenticated Spark connection.
type ConsoleDispatcher interface {
	Console(context.Context, string, string, func(model.ConsoleEvent) error) error
}

type consoleChecker interface {
	CheckConsole(string) error
}

// CheckConsole lets HTTP report a Spark rejection before opening the stream.
func (s *ServerLifecycleService) CheckConsole(sparkID string) error {
	if s.consoleCheck != nil {
		if err := s.consoleCheck.CheckConsole(sparkID); err != nil {
			return errors.Join(ErrDeploymentUnavailable, err)
		}
	}

	return nil
}

// StreamConsole reads saved placement without deploying or locking lifecycle operations.
func (s *ServerLifecycleService) StreamConsole(ctx context.Context, id string, emit func(model.ConsoleEvent) error) error {
	server, err := s.Servers.Get(ctx, id)
	if err != nil {
		return err
	}

	node, err := s.Sparks.Get(ctx, server.SparkID)
	if err != nil {
		return err
	}

	if node.Disabled || s.console == nil {
		return ErrDeploymentUnavailable
	}

	if err := s.console.Console(ctx, node.ID, id, emit); err != nil {
		return errors.Join(ErrDeploymentUnavailable, err)
	}

	return nil
}
