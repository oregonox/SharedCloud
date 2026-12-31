// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rclone/rclone/backend/local"
	"github.com/rclone/rclone/fs/config/configmap"
)

// Repeats something in the background. Every run only does what is missing, so
// it can be interrupted at any time.
type worker struct {
	// Returns whether nothing is missing anymore.
	run func(ctx context.Context) bool
	// When to check again and when to try again after a problem.
	interval time.Duration
	retry    time.Duration

	wake    chan struct{}
	started chan struct{}
	ended   chan struct{}
	closing chan struct{}

	// Held while running.
	work sync.Mutex

	mutex   sync.Mutex
	cancel  context.CancelFunc
	checked time.Time
	closed  bool
}

func newWorker(interval time.Duration, retry time.Duration, run func(ctx context.Context) bool) *worker {
	return &worker{
		run: run, interval: interval, retry: retry,
		wake: make(chan struct{}, 1), started: make(chan struct{}),
		ended: make(chan struct{}), closing: make(chan struct{}),
	}
}

func (w *worker) start() {
	close(w.started)
	go func() {
		defer close(w.ended)
		done := w.runNow()
		for {
			wait := w.interval
			if !done {
				wait = w.retry
			}
			timer := time.NewTimer(wait)
			select {
			case <-w.closing:
				timer.Stop()
				return
			case <-w.wake:
			case <-timer.C:
			}
			timer.Stop()
			done = w.runNow()
		}
	}()
}

// This blocks for as long as it takes.
func (w *worker) runNow() bool {
	w.work.Lock()
	defer w.work.Unlock()

	w.mutex.Lock()
	if w.closed {
		w.mutex.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	w.mutex.Unlock()
	defer cancel()

	done := w.run(ctx) && ctx.Err() == nil
	w.mutex.Lock()
	defer w.mutex.Unlock()
	w.cancel = nil
	if done {
		w.checked = time.Now()
	}
	return done
}

func (w *worker) request() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Interrupt the current run.
func (w *worker) stop() {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	if w.cancel != nil {
		w.cancel()
	}
}

// Start again because something is different now.
func (w *worker) restart() {
	w.stop()
	w.request()
}

// Do something while nothing is running, and start again afterwards.
func (w *worker) paused(block func()) {
	w.stop()
	w.work.Lock()
	block()
	w.work.Unlock()
	w.request()
}

// Whether it is a while ago that everything was up to date.
func (w *worker) isOld(age time.Duration) bool {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	return time.Since(w.checked) > age
}

func (w *worker) close() {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	if !w.closed {
		w.closed = true
		close(w.closing)
	}
	if w.cancel != nil {
		w.cancel()
	}
}

// Wait until nothing is running anymore after closing it.
func (w *worker) wait() {
	select {
	case <-w.started:
		<-w.ended
	default:
	}
}

// Clouds may need minutes for noticing that there is no connection anymore. This
// returns as soon as the context ends, even if the block still runs.
func until[T any](ctx context.Context, block func() (T, error)) (T, error) {
	type answer struct {
		value T
		err   error
	}
	answers := make(chan answer, 1)
	go func() {
		value, err := block()
		answers <- answer{value, err}
	}()
	select {
	case a := <-answers:
		return a.value, a.err
	case <-ctx.Done():
		var none T
		return none, ctx.Err()
	}
}

// Whether using the internet is free. Only phones know that. This is also false
// if there is no connection.
func (a *App) isUnmetered() bool {
	output, err := a.host.Call("unmetered", "{}")
	return err != nil || output != "false"
}

// Cancel something as soon as it would cost money.
func (a *App) whileUnmetered(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !a.isUnmetered() {
					cancel()
				}
			}
		}
	}()
	return ctx, cancel
}

// The free space on the device or -1 if it is unknown.
func freeSpace(dir string) int64 {
	f, err := local.NewFs(context.Background(), "local", filepath.Clean(dir), configmap.Simple{})
	if err != nil {
		return -1
	}
	about := f.Features().About
	if about == nil {
		return -1
	}
	usage, err := about(context.Background())
	if err != nil || usage.Free == nil {
		return -1
	}
	return *usage.Free
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
