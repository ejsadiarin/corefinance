package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
	// The zone database built in: the image has none (chainguard/static
	// dropped it), and without it every owner's zone reads as UTC.
	_ "time/tzdata"

	"github.com/jackc/pgx/v5/pgxpool"

	schema "github.com/ejsadiarin/corefinance/internal/db"
	db "github.com/ejsadiarin/corefinance/internal/db/sqlc"
	"github.com/ejsadiarin/corefinance/internal/logger"
	"github.com/ejsadiarin/corefinance/internal/materialize"
	"github.com/ejsadiarin/corefinance/internal/rates"

	_ "github.com/joho/godotenv/autoload"
)

// Env: DATABASE_URL (or DB_*). Entries are dated in each user's last-seen
// timezone (the zone their last request's token carried; UTC if none), read
// from corefinance's own database.
//
// Flags:
//   --once  run one materialization pass and exit (one-shot jobs, tests)

func dsn() string {
	// NOTE: no search_path handling here by design. Schema scoping lives
	// exclusively in the connecting role's default
	// (ALTER ROLE <app> SET search_path = corefinance), which is the only
	// mechanism that survives connection poolers. Set it in every
	// environment, including local dev.
	if connStr := os.Getenv("DATABASE_URL"); connStr != "" {
		return connStr
	}
	return fmt.Sprintf(
		"postgres://%s:%s@%s:%s/%s?sslmode=disable",
		os.Getenv("DB_USERNAME"),
		os.Getenv("DB_PASSWORD"),
		os.Getenv("DB_HOST"),
		os.Getenv("DB_PORT"),
		os.Getenv("DB_DATABASE"),
	)
}

func buildPool() *pgxpool.Pool {
	config, err := pgxpool.ParseConfig(dsn())
	if err != nil {
		slog.Error("main.buildPool: failed to parse pool config", "error", err)
		panic(err)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		slog.Error("main.buildPool: unable to create pgxpool", "error", err)
		panic(err)
	}
	if err := pool.Ping(context.Background()); err != nil {
		slog.Error("main.buildPool: unable to ping database", "error", err)
		panic(err)
	}
	if err := schema.CheckVersion(context.Background(), pool); err != nil {
		slog.Error("not starting", "error", err)
		os.Exit(1)
	}
	return pool
}

func runOnce(ctx context.Context, pool *pgxpool.Pool, queries *db.Queries, zones materialize.Zones, provider rates.Provider) int {
	today := time.Now()
	n, err := materialize.MaterializeDueWithRates(ctx, pool, queries, zones, today, provider)
	if err != nil {
		// Some users (a failed zone read, a failed write) or rules (no
		// exchange rate) were skipped; the rest were filled, and the skipped
		// ones are retried next pass.
		slog.Warn("main.runOnce: materialize pass skipped some users or rules", "inserted", n, "error", err)
		return 1
	}
	// Passes run at least every maxSleep; only ones that did something are news.
	if n > 0 {
		slog.Info("main.runOnce: materialize pass complete", "inserted", n)
	} else {
		slog.Debug("main.runOnce: materialize pass complete", "inserted", n)
	}
	return 0
}

func main() {
	once := flag.Bool("once", false, "run one materialization pass and exit")
	flag.Parse()

	logger.Setup()

	pool := buildPool()
	defer pool.Close()
	queries := db.New(pool)

	zones := materialize.SeenZones{Queries: queries}
	provider := rates.FromEnv()

	if *once {
		os.Exit(runOnce(context.Background(), pool, queries, zones, provider))
	}

	// Long-running mode (#16): a pass, then sleep until the earliest rule's
	// next occurrence starts, checking at least every maxSleep (6 hours) for
	// rules saved in the meantime (by the API, in another process).
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	slog.Info("main: worker started, filling rules as they fall due")
	for {
		failed := runOnce(ctx, pool, queries, zones, provider) != 0
		if failed {
			slog.Info("main: retrying what was skipped at the next wake")
		}
		wait := untilNextWake(ctx, queries, time.Now(), failed)
		select {
		case <-ctx.Done():
			slog.Info("main: worker shutting down")
			return
		case <-time.After(wait):
		}
	}
}

// maxSleep caps how long the worker sleeps between passes. Saving a rule
// already fills its due entries (the API runs the same pass), so the cap only
// bounds one case: a rule saved while the worker sleeps whose first future
// occurrence falls before the planned wake. Rules are daily or longer and
// entries are dated, so that entry is at most this late on its own day. The
// cap is long so that a database billed by compute time can scale to zero
// between passes (coregateway ADR-0007).
const maxSleep = 6 * time.Hour

// retrySleep is the cap after a failed pass or wake lookup (a database blip),
// so the skipped work is retried soon instead of at the next 6-hour wake.
const retrySleep = 15 * time.Minute

// untilNextWake is how long to sleep before the next pass: until the earliest
// next occurrence, at least a second and at most maxSleep, or retrySleep
// when the pass before failed.
func untilNextWake(ctx context.Context, queries db.Querier, now time.Time, passFailed bool) time.Duration {
	limit := maxSleep
	if passFailed {
		limit = retrySleep
	}
	wake, err := materialize.NextWake(ctx, queries, now)
	if err != nil {
		if errors.Is(err, materialize.ErrNothingDue) {
			return limit
		}
		slog.Error("main.untilNextWake: next wake lookup failed", "error", err)
		return retrySleep
	}
	return min(max(wake.Sub(now), time.Second), limit)
}
