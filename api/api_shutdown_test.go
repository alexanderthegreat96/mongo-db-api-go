package api

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestShutdownWaitsForRunningRequests(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, finish := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-finish
		w.WriteHeader(http.StatusNoContent)
	})

	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- serve(ctx, listener, handler) }()

	code := make(chan int, 1)
	go func() {
		response, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			t.Error(err)
			code <- 0
			return
		}
		response.Body.Close()
		code <- response.StatusCode
	}()

	<-started
	stop()
	select {
	case <-stopped:
		t.Fatal("stopped while a request was running")
	case <-time.After(100 * time.Millisecond):
	}
	close(finish)
	if got := <-code; got != http.StatusNoContent {
		t.Errorf("expected 204, got %d", got)
	}
	if err := <-stopped; err != nil {
		t.Error(err)
	}
}
