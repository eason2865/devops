// Command devops runs an isolated local demonstration with synthetic accounts only.
package main

import (
	"context"
	"devops/internal/api"
	"devops/internal/build"
	"devops/internal/projects"
	_ "embed"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

//go:embed schema.sql
var baseSchema string

//go:embed internal/build/schema.sql
var buildSchema string

func prepare(ctx context.Context, p *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(74261901)"); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, "select to_regnamespace('cicd_demo') is not null").Scan(&exists); err != nil {
			return err
		}
		if exists {
			var version int
			if err := tx.QueryRow(ctx, "select version from demo_metadata").Scan(&version); err != nil || version != 2 {
				return errors.New("unrecognized cicd_demo schema; use a separate empty local database")
			}
			return nil
		}
		_, err := tx.Exec(ctx, "CREATE SCHEMA cicd_demo;"+baseSchema+buildSchema+`
    CREATE TABLE demo_metadata(version int PRIMARY KEY);
    INSERT INTO demo_metadata VALUES (2);
    INSERT INTO principal(display_name,is_admin) VALUES
    ('平台管理员',true),('林澈 · 维护者',false),('周宁 · 开发者',false),('陈晨 · 测试人员',false);`)
		return err
	})
}
func endpoints() *http.ServeMux {
	m := http.NewServeMux()
	projects.Register(m)
	build.Register(m)
	api.Handle(m, "GET /api/projects/{id}/artifacts/{artifact_id}/download", download)
	return m
}
func routes(p *pgxpool.Pool) http.Handler {
	return api.Local(p, endpoints())
}
func run(ctx context.Context) error {
	if os.Getenv("LOCAL_DEMO") != "1" || os.Getenv("DATABASE_URL") == "" {
		return errors.New("require LOCAL_DEMO=1 and a dedicated local DATABASE_URL")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		return errors.New("invalid database settings")
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || len(cfg.ConnConfig.Fallbacks) > 0 {
		return errors.New("use a single 127.0.0.1 database with sslmode=disable")
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = "cicd_demo"
	cfg.ConnConfig.ConnectTimeout = 3 * time.Second
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer p.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:8080")
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := prepare(ctx, p); err != nil {
		return err
	}
	srv := &http.Server{Addr: "127.0.0.1:8080", Handler: routes(p), ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	workCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- build.Work(workCtx, p) }()
	serverErr := make(chan error, 1)
	go func() { serverErr <- srv.Serve(listener) }()
	log.Print("local demo API on http://127.0.0.1:8080")
	select {
	case <-ctx.Done():
	case err = <-serverErr:
	case e := <-done:
		stop()
		_ = srv.Close()
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("worker stopped: %w", e)
	}
	stop()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	<-done
	return err
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	entry := run
	if len(os.Args) > 1 {
		entry = staging
	}
	if err := entry(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}
