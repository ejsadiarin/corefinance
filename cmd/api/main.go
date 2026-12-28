package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	// The zone database built in: the image has none (chainguard/static
	// dropped it), and without it every owner's zone reads as UTC.
	_ "time/tzdata"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ejsadiarin/corefinance/internal/auth"
	schema "github.com/ejsadiarin/corefinance/internal/db"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/logger"
	"github.com/ejsadiarin/corefinance/internal/rates"
	"github.com/ejsadiarin/corefinance/internal/server"

	_ "github.com/joho/godotenv/autoload"
)

func gracefulShutdown(apiServer *http.Server, pool *pgxpool.Pool, done chan bool) {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	<-ctx.Done()

	slog.Info("shutting down gracefully, press Ctrl+C again to force")
	stop()

	// Give in-flight requests 5s to complete
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := apiServer.Shutdown(ctx); err != nil {
		slog.Error("server forced to shutdown", "error", err)
	}

	pool.Close()
	slog.Info("database pool closed")
	slog.Info("server exiting")

	done <- true
}

func buildPool() *pgxpool.Pool {
	connStr := os.Getenv("DATABASE_URL")
	if connStr == "" {
		connStr = fmt.Sprintf(
			"postgres://%s:%s@%s:%s/%s?sslmode=disable",
			os.Getenv("DB_USERNAME"),
			os.Getenv("DB_PASSWORD"),
			os.Getenv("DB_HOST"),
			os.Getenv("DB_PORT"),
			os.Getenv("DB_DATABASE"),
		)
	}
	// NOTE: no search_path handling here by design. Schema scoping lives
	// exclusively in the connecting role's default
	// (ALTER ROLE <app> SET search_path = corefinance), which is the only
	// mechanism that survives connection poolers. Set it in every
	// environment, including local dev.

	config, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		slog.Error("failed to parse pool config", "error", err)
		panic(err)
	}

	config.MaxConns = 20
	config.MinConns = 2
	config.MaxConnLifetime = time.Hour
	config.MaxConnIdleTime = 30 * time.Minute
	config.HealthCheckPeriod = time.Minute

	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		slog.Error("unable to create pgxpool", "error", err)
		panic(err)
	}

	if err := pool.Ping(context.Background()); err != nil {
		slog.Error("unable to ping database", "error", err)
		panic(err)
	}
	if err := schema.CheckVersion(context.Background(), pool); err != nil {
		slog.Error("not starting", "error", err)
		os.Exit(1)
	}

	slog.Info("database pool connected")
	return pool
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	logger.Setup()

	pool := buildPool()
	defer pool.Close()

	queries := db.New(pool)

	port, _ := strconv.Atoi(os.Getenv("PORT"))
	if port == 0 {
		port = 6969
	}

	// Internal JWT identity: the gateway is the sole signer, this service
	// holds public material only. Fail closed when unverifiable.
	verifier, err := auth.NewVerifier(auth.Config{
		Issuer:   getenv("JWT_ISSUER", "https://gateway.internal"),
		Audience: getenv("JWT_AUDIENCE", "corefinance"),
		JWKSURL:  getenv("JWT_JWKS_URL", "https://gateway.internal/.well-known/jwks.json"),
		PublicPaths: []string{
			"/api/budget/priority-groups",
		},
	})
	if err != nil {
		slog.Error("failed to establish JWT verification", "error", err)
		os.Exit(1)
	}

	provider := rates.FromEnv()
	ratesCtx, stopRates := context.WithCancel(context.Background())
	defer stopRates()
	go provider.Run(ratesCtx)

	srv := server.New(port, pool, queries, verifier, provider)

	done := make(chan bool, 1)
	go gracefulShutdown(srv, pool, done)

	slog.Info("server starting", "port", port)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("server error", "error", err)
	}

	<-done
	slog.Info("graceful shutdown complete")
}
