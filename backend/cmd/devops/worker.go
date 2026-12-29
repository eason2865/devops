package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"time"

	"devops/internal/build"
	"devops/internal/service"
)

func command(parent context.Context, cmd string) error {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	db, err := service.Database(ctx, "worker")
	if err != nil {
		return err
	}
	defer db.Close()
	return build.Command(ctx, db, cmd, os.Stdin, os.Stdout)
}

func health(ready func(context.Context) bool) *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !ready(r.Context()) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return m
}

func runWorker(ctx context.Context) error {
	pool, err := service.Database(ctx, "worker")
	if err != nil {
		return err
	}
	defer pool.Close()
	listener, err := net.Listen("tcp", ":8081")
	if err != nil {
		return err
	}
	worker := build.NewWorker(pool)
	mux := health(worker.Ready)
	worker.Register(mux)
	return service.Serve(ctx, listener, mux, worker.Run)
}
