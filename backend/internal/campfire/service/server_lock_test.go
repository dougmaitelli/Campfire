package service

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLifecycleAndDeliveryShareServerLock(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	lifecycle := &ServerLifecycleService{}
	delivery := &lifecycle.DeploymentService

	release, err := lifecycle.lockServer(ctx, "game")
	if err != nil {
		t.Fatal(err)
	}

	blocked, stop := context.WithCancel(ctx)
	stop()

	if unlock, err := delivery.lockServer(blocked, "game"); !errors.Is(err, context.Canceled) {
		if unlock != nil {
			unlock()
		}

		t.Fatalf("delivery bypassed the lifecycle lock: %v", err)
	}

	other, err := lifecycle.lockServer(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}

	other()
	release()

	again, err := delivery.lockServer(ctx, "game")
	if err != nil {
		t.Fatal(err)
	}

	again()
}
