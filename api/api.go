package api

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alexanderthegreat96/mongo-db-api-go/apikeys"
	"github.com/alexanderthegreat96/mongo-db-api-go/config"
	"github.com/alexanderthegreat96/mongo-db-api-go/driver"
)

const (
	readTimeout = 60 * time.Second
	// covers reading the request and the longest operation, an insert
	writeTimeout = readTimeout + driver.InsertTimeout + 30*time.Second
	// lets a running insert finish before the process exits
	shutdownTimeout = driver.InsertTimeout + 5*time.Second
)

// RunApi serves the API until it fails or the process is told to stop.
func RunApi(mongoDb *driver.MongoDBHandler, cfg *config.Config) error {
	store := apikeys.Open(cfg.APIKeysFile())
	keys, err := store.List()
	if err != nil {
		return fmt.Errorf("unable to read the API keys: %w", err)
	}
	switch {
	case cfg.IsDev():
		log.Println("WARNING: development mode, authentication is disabled")
	case cfg.APIKey() == "" && len(keys) == 0:
		log.Println("WARNING: there are no API keys, every request will be refused. Add one with: keys add NAME")
	}

	router, err := NewRouter(mongoDb, cfg, store)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(cfg.APIHost(), cfg.APIPort()))
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, listener, router)
}

// serve handles requests until ctx ends, then lets running requests finish.
func serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       2 * time.Minute,
	}

	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	log.Println("Shutting down, waiting for running requests to finish...")
	shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return server.Shutdown(shutdown)
}
