package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestShutdownWithActiveRequest(t *testing.T) {
	for _, force := range []bool{false, true} {
		name := "drain"
		if force {
			name = "deadline"
		}
		t.Run(name, func(t *testing.T) {
			testCtx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			ctx, stop := context.WithCancel(testCtx)
			defer stop()
			entered := make(chan struct{})
			release := make(chan struct{})
			stopping := make(chan struct{})
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(entered)
				select {
				case <-release:
					w.WriteHeader(http.StatusNoContent)
				case <-r.Context().Done():
				case <-testCtx.Done():
				}
			})}
			server.RegisterOnShutdown(func() { close(stopping) })
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			timeout := 3 * time.Second
			if force {
				timeout = 100 * time.Millisecond
			}
			done := make(chan error, 1)
			go func() { done <- serve(ctx, server, ln, timeout, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
			request, err := http.NewRequestWithContext(testCtx, "GET", "http://"+ln.Addr().String(), nil)
			if err != nil {
				t.Fatal(err)
			}
			result := make(chan int, 1)
			go func() {
				resp, err := http.DefaultClient.Do(request)
				if err != nil {
					result <- 0
					return
				}
				resp.Body.Close()
				result <- resp.StatusCode
			}()
			select {
			case <-entered:
			case <-testCtx.Done():
				t.Fatal("request did not start")
			}
			stop()
			select {
			case <-stopping:
			case <-testCtx.Done():
				t.Fatal("shutdown did not start")
			}
			if !force {
				close(release)
			}
			select {
			case err := <-done:
				if force && !errors.Is(err, context.DeadlineExceeded) || !force && err != nil {
					t.Fatalf("shutdown: %v", err)
				}
			case <-testCtx.Done():
				t.Fatal("server did not stop")
			}
			select {
			case status := <-result:
				if force && status != 0 || !force && status != 204 {
					t.Fatalf("client status %d", status)
				}
			case <-testCtx.Done():
				t.Fatal("request did not finish")
			}
		})
	}
}
