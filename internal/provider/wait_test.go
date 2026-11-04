package provider

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lyngbak-cloud/lyngbak-go"
)

func TestWaitForBackoffAndTimeout(t *testing.T) {
	waitBaseDelay = time.Millisecond
	n := 0
	err := waitFor(context.Background(), time.Second, func(context.Context) (bool, error) {
		n++
		return n == 3, nil
	})
	require(t, err == nil && n == 3)

	boom := errors.New("boom")
	err = waitFor(context.Background(), time.Second, func(context.Context) (bool, error) { return false, boom })
	require(t, err == boom)

	start := time.Now()
	err = waitFor(context.Background(), 100*time.Millisecond, func(context.Context) (bool, error) { return false, nil })
	require(t, err != nil && strings.Contains(err.Error(), "timeout"))
	require(t, time.Since(start) < 150*time.Millisecond)
}

func TestWaitGone(t *testing.T) {
	waitBaseDelay = time.Millisecond
	err := waitGone(context.Background(), time.Second, func(context.Context) error { return &lyngbak.APIError{StatusCode: 404} })
	require(t, err == nil)
	boom := errors.New("boom")
	err = waitGone(context.Background(), time.Second, func(context.Context) error { return boom })
	require(t, err == boom)
	n := 0
	err = waitGone(context.Background(), time.Second, func(context.Context) error {
		n++
		if n < 3 {
			return nil
		}
		return &lyngbak.APIError{StatusCode: 404}
	})
	require(t, err == nil && n == 3)
}
