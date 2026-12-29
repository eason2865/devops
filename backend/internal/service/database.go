package service

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

func Database(ctx context.Context, mode string) (*pgxpool.Pool, error) {
	if mode != "api" && mode != "worker" {
		return nil, errors.New("unknown database role")
	}
	cfg, err := pgxpool.ParseConfig("host=db dbname=devops sslmode=disable connect_timeout=3")
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.User = "devops_" + mode
	cfg.ConnConfig.Password, err = Secret(mode)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 10
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}

	// Rollback images still require revision 1. New images accept compatible
	// additions but must see every migration in their own required prefix.
	const required = 32
	var ready bool
	err = p.QueryRow(ctx, `
		SELECT (SELECT count(*)=1 AND min(revision)=1 FROM schema_revision)
		   AND (SELECT count(*)=$1 FROM schema_migrations WHERE version BETWEEN 1 AND $1)
	`, required).Scan(&ready)
	if err != nil || !ready {
		p.Close()
		if err != nil {
			return nil, fmt.Errorf("check database migrations (run make init): %w", err)
		}
		return nil, fmt.Errorf("database requires revision 1 and migrations through %03d: run make init", required)
	}
	return p, nil
}

func Secret(name string) (string, error) {
	data, err := os.ReadFile("/run/secrets/" + name)
	s := strings.TrimSpace(string(data))
	_, invalid := hex.DecodeString(s)
	if err != nil || invalid != nil || len(s) != 64 {
		return "", fmt.Errorf("missing or invalid credential for %s", name)
	}
	return s, nil
}
