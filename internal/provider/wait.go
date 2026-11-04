package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/lyngbak-cloud/lyngbak-go"
)

var waitBaseDelay = time.Second

const waitMaxDelay = 10 * time.Second

func waitFor(ctx context.Context, timeout time.Duration, poll func(context.Context) (bool, error)) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for n := uint(0); ; n++ {
		done, err := poll(ctx)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		delay := waitBaseDelay << min(n, 20)
		if delay > waitMaxDelay || delay <= 0 {
			delay = waitMaxDelay
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("timeout after %s waiting for ready state", timeout)
		case <-timer.C:
		}
	}
}

func waitGone(ctx context.Context, timeout time.Duration, get func(context.Context) error) error {
	return waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		err := get(ctx)
		if err == nil {
			return false, nil
		}
		if lyngbak.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
}
