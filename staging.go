package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"devops/internal/api"
	"devops/internal/build"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Only the internal Compose network reaches this listener. The web gateway
// validates the public Host and publishes a single loopback port.
func staging(ctx context.Context) error {
	mode := os.Args[1]
	if mode != "api" && mode != "worker" {
		return errors.New("unknown service")
	}
	cfg, err := pgxpool.ParseConfig("host=db dbname=devops sslmode=disable connect_timeout=3")
	if err != nil {
		return err
	}
	cfg.ConnConfig.User = "devops_" + mode
	cfg.ConnConfig.Password, err = secret(mode)
	if err != nil {
		return err
	}
	cfg.MaxConns = 10
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer p.Close()
	var version int
	if err := p.QueryRow(ctx, "select revision from schema_revision").Scan(&version); err != nil || version != 1 {
		return errors.New("database not ready or unsupported revision")
	}
	if mode == "worker" {
		return build.Work(ctx, p)
	}
	keys := map[int64]string{}
	seen := map[string]bool{}
	for i, name := range []string{"admin", "maintainer", "developer", "tester"} {
		v, err := secret(name)
		if err != nil {
			return err
		}
		if seen[v] {
			return errors.New("duplicate credentials")
		}
		seen[v] = true
		keys[int64(i+1)] = v
	}
	srv := &http.Server{Addr: ":8080", Handler: api.Staging(p, endpoints(), keys), ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		c, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		return srv.Shutdown(c)
	}
}
func secret(name string) (string, error) {
	data, err := os.ReadFile("/run/secrets/" + name)
	s := strings.TrimSpace(string(data))
	_, invalid := hex.DecodeString(s)
	if err != nil || invalid != nil || len(s) != 64 {
		return "", fmt.Errorf("missing or invalid credential for %s", name)
	}
	return s, nil
}
