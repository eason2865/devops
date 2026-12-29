package main

import (
	"context"
	"errors"
	"net"

	"devops/internal/api"
	"devops/internal/insights"
	"devops/internal/server"
	"devops/internal/service"
)

func runServer(ctx context.Context) error {
	p, err := service.Database(ctx, "api")
	if err != nil {
		return err
	}
	defer p.Close()
	go insights.Observe(ctx)
	keys, err := credentials(service.Secret)
	if err != nil {
		return err
	}
	handler, err := api.Console(p, server.Endpoints(), keys)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", ":8080")
	if err != nil {
		return err
	}
	return service.Serve(ctx, listener, handler, nil)
}

func credentials(read func(string) (string, error)) (map[int64]string, error) {
	keys := map[int64]string{}
	seen := map[string]bool{}
	for i, name := range []string{"admin", "maintainer", "developer", "tester"} {
		v, err := read(name)
		if err != nil {
			return nil, err
		}
		if seen[v] {
			return nil, errors.New("duplicate credentials")
		}
		seen[v] = true
		keys[int64(i+1)] = v
	}

	return keys, nil
}
