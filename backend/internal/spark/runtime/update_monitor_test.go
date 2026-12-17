package runtime

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type updatePollHost struct {
	ContainerHost
	steam, registry func(context.Context)
}

func (h *updatePollHost) PublicSteamBuild(ctx context.Context, _ uint32) (uint64, error) {
	h.steam(ctx)
	return 0, ctx.Err()
}

func (h *updatePollHost) RegistryImage(ctx context.Context, _ string) (RegistryImage, error) {
	h.registry(ctx)
	return RegistryImage{}, ctx.Err()
}

func startUpdatePoll(t *testing.T, host *updatePollHost) (*Manager, context.CancelFunc, <-chan struct{}) {
	ctx, cancel := context.WithCancel(t.Context())
	m := &Manager{ctx: ctx, containerHost: host}
	done := make(chan struct{})

	go func() {
		m.watchUpdates()
		close(done)
	}()

	synctest.Wait()

	return m, cancel, done
}

func trackUpdatePair(m *Manager, n int) {
	id := strconv.Itoa(n)
	m.steam.observe(id, uint32(n), true, time.Now())
	m.images.track(id, "game:"+id, true, time.Now())
}

func TestUpdatePollingSkipsBusySourceWithoutDelayingOther(t *testing.T) {
	for _, busy := range []string{"steam", "registry"} {
		t.Run(busy, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var slow, fast atomic.Int32

				release := make(chan struct{})

				host := &updatePollHost{
					steam:    func(context.Context) { slow.Add(1); <-release },
					registry: func(context.Context) { fast.Add(1) },
				}
				if busy == "registry" {
					host.steam, host.registry = host.registry, host.steam
				}

				m, cancel, done := startUpdatePoll(t, host)
				check := func(wantSlow, wantFast int32) {
					t.Helper()
					synctest.Wait()

					if slow.Load() != wantSlow || fast.Load() != wantFast {
						t.Errorf("slow/fast calls = %d/%d, want %d/%d", slow.Load(), fast.Load(), wantSlow, wantFast)
					}
				}

				trackUpdatePair(m, 1)
				time.Sleep(updateSweepInterval)
				check(1, 1)
				trackUpdatePair(m, 2)
				time.Sleep(updateSweepInterval)
				check(1, 2)
				close(release)
				check(1, 2) // No queued sweep starts on release.
				time.Sleep(updateSweepInterval)
				check(2, 2)
				cancel()
				<-done
			})
		})
	}
}

func TestUpdatePollingBoundsAndDrainsBothSources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var steam, images, canceled atomic.Int32

		release := make(chan struct{})
		block := func(calls *atomic.Int32) func(context.Context) {
			return func(ctx context.Context) {
				calls.Add(1)
				<-ctx.Done()
				canceled.Add(1)
				<-release // Cleanup can outlive cancellation.
			}
		}

		m, cancel, done := startUpdatePoll(t, &updatePollHost{steam: block(&steam), registry: block(&images)})
		for n := 1; n <= 8; n++ {
			trackUpdatePair(m, n)
		}

		time.Sleep(updateSweepInterval)
		synctest.Wait()

		if steam.Load() != 2 || images.Load() != 2 {
			t.Errorf("concurrent checks: steam=%d registry=%d", steam.Load(), images.Load())
		}

		cancel()
		synctest.Wait()

		if canceled.Load() != 4 {
			t.Errorf("only %d workers saw cancellation", canceled.Load())
		}

		select {
		case <-done:
			t.Error("poller exited before lookup cleanup")
		default:
		}

		close(release)
		<-done

		if steam.Load() != 2 || images.Load() != 2 {
			t.Error("started pending checks after cancellation")
		}
	})
}

func TestUpdateSweepMakesProgressAroundStalledLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var monitor updateMonitor[int, int]
		for key := 1; key <= 6; key++ {
			monitor.track(strconv.Itoa(key), key, true, time.Now())
		}

		var stalled, localReads atomic.Int32

		release := make(chan struct{})

		done := make(chan struct{})
		go func() {
			defer close(done)

			monitor.sweep(t.Context(), time.Now, func(_ context.Context, key int) (int, error) {
				if stalled.CompareAndSwap(0, int32(key)) {
					<-release
				}

				return key, nil
			}, func(_ string, key int) int {
				localReads.Add(1)
				return key + 1
			})
		}()

		synctest.Wait()

		for key := 1; key <= 6; key++ {
			id := strconv.Itoa(key)
			if key == int(stalled.Load()) {
				monitor.track(id, key, false, time.Now())
				continue
			}

			local, remote := monitor.track(id, key, true, time.Now())
			if local != key+1 || remote != key {
				t.Errorf("key %d stalled behind another lookup: local=%d remote=%d", key, local, remote)
			}
		}

		close(release)
		<-done

		if localReads.Load() != 5 {
			t.Errorf("local reads = %d, want only the five still-active targets", localReads.Load())
		}
	})
}
