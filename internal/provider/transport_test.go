package provider

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflogtest"
)

func init() {
	retryBaseDelay = time.Millisecond
}

func do(t *testing.T, ctx context.Context, method, url, body string) *http.Response {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: newTransport(http.DefaultTransport)}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestTransportRetriesGetOn503(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) < 3 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	resp := do(t, context.Background(), "GET", srv.URL, "")
	require(t, resp.StatusCode == 200 && atomic.LoadInt32(&hits) == 3)
}

func TestTransportRetriesPostOn429Only(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(503)
	}))
	resp := do(t, context.Background(), "POST", srv.URL, "{}")
	srv.Close()
	require(t, resp.StatusCode == 503 && atomic.LoadInt32(&hits) == 1)

	hits = 0
	var bodies []string
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if atomic.AddInt32(&hits, 1) == 1 {
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(201)
	}))
	defer srv.Close()
	resp = do(t, context.Background(), "POST", srv.URL, `{"a":1}`)
	require(t, resp.StatusCode == 201 && atomic.LoadInt32(&hits) == 2)
	require(t, len(bodies) == 2 && bodies[0] == `{"a":1}` && bodies[1] == `{"a":1}`)
}

func TestTransportHonorsRetryAfter(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	start := time.Now()
	resp := do(t, context.Background(), "GET", srv.URL, "")
	require(t, resp.StatusCode == 200 && time.Since(start) >= time.Second)
}

func TestTransportGivesUp(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(502)
	}))
	defer srv.Close()
	resp := do(t, context.Background(), "GET", srv.URL, "")
	require(t, resp.StatusCode == 502 && atomic.LoadInt32(&hits) == 5)
}

func TestTransportLogsNoBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.Write([]byte(`{"token":"t0k"}`))
	}))
	defer srv.Close()
	var buf bytes.Buffer
	ctx := tflogtest.RootLogger(context.Background(), &buf)
	resp := do(t, ctx, "GET", srv.URL+"/things/1", `{"value":"s3cr3t"}`)
	io.Copy(io.Discard, resp.Body)
	out := buf.String()
	require(t, !strings.Contains(out, "s3cr3t") && !strings.Contains(out, "t0k"))
	require(t, strings.Contains(out, "GET") && strings.Contains(out, "/things/1") && strings.Contains(out, "200"))
}
