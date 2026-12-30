package service

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var databaseHost = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?(\.[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)+$`)

func Database(ctx context.Context, mode string) (*pgxpool.Pool, error) {
	if mode != "api" && mode != "worker" {
		return nil, errors.New("unknown database role")
	}
	// Only an absent host selects the bundled local database.
	endpoint := "host=db sslmode=disable"
	if host, external := os.LookupEnv("DEVOPS_DB_HOST"); external {
		if len(host) > 253 || !databaseHost.MatchString(host) || strings.Trim(host, "0123456789.") == "" {
			return nil, errors.New("DEVOPS_DB_HOST must be a lower-case DNS name without scheme or port")
		}
		endpoint = "host=" + host + " sslmode=verify-full sslrootcert=/run/devops-db/ca.crt"
	}
	cfg, err := pgxpool.ParseConfig(endpoint + " port=5432 dbname=devops connect_timeout=3")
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
	const required = 51
	var ready bool
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err = p.QueryRow(probe, `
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
