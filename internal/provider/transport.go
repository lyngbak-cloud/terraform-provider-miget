package provider

import (
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

const (
	maxAttempts   = 5
	maxRetryDelay = 10 * time.Second
)

var retryBaseDelay = time.Second

type retryTransport struct {
	base http.RoundTripper
}

func newTransport(base http.RoundTripper) http.RoundTripper {
	return &retryTransport{base: base}
}

func retryableStatus(method string, status int) bool {
	switch status {
	case http.StatusTooManyRequests:
		return true
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return method != http.MethodPost
	}
	return false
}

func retryDelay(resp *http.Response, attempt int) time.Duration {
	if v := resp.Header.Get("Retry-After"); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
			return time.Duration(secs) * time.Second
		}
	}
	d := retryBaseDelay << attempt
	if d > maxRetryDelay || d <= 0 {
		d = maxRetryDelay
	}
	return d
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	for attempt := 0; ; attempt++ {
		attemptReq := req
		if attempt > 0 && req.GetBody != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			attemptReq = req.Clone(ctx)
			attemptReq.Body = body
		}
		resp, err := t.base.RoundTrip(attemptReq)
		if err != nil {
			return nil, err
		}
		tflog.Debug(ctx, "miget api", map[string]any{
			"method":  req.Method,
			"path":    req.URL.Path,
			"status":  resp.StatusCode,
			"attempt": attempt + 1,
		})
		if !retryableStatus(req.Method, resp.StatusCode) || attempt+1 >= maxAttempts {
			return resp, nil
		}
		if req.Body != nil && req.GetBody == nil {
			return resp, nil
		}
		delay := retryDelay(resp, attempt)
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
