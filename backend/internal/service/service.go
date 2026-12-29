// Package service manages process lifecycle for each backend role.
package service

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func Main(run func(context.Context) error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

// Serve owns the listener. A worker loop, when supplied, must stop before
// the caller closes its database pool.
func Serve(ctx context.Context, listener net.Listener, handler http.Handler, loop func(context.Context) error) error {
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var workerDone chan error
	if loop != nil {
		workerDone = make(chan error, 1)
		go func() { workerDone <- loop(ctx) }()
	}
	serverDone := make(chan error, 1)
	go func() { serverDone <- srv.Serve(listener) }()
	log.Printf("listening on %s", listener.Addr())
	var err error
	select {
	case <-ctx.Done():
	case err = <-serverDone:
	case err = <-workerDone:
		workerDone = nil
		if ctx.Err() == nil && err == nil {
			err = errors.New("worker stopped unexpectedly")
		}
	}
	cancel()
	shutdown, stop := context.WithTimeout(context.Background(), 8*time.Second)
	defer stop()
	if e := srv.Shutdown(shutdown); e != nil {
		_ = srv.Close()
		err = errors.Join(err, e)
	}
	if workerDone != nil {
		<-workerDone
	}
	return err
}
