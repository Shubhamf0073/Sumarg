// Package platformdb is the superadmin/worker side of the database: it connects as sf_platform, which BYPASSES
// Row-Level Security. Only internal/admin, internal/worker and cmd/ may import it — depguard fails the lint if
// tenant code does (CLAUDE.md invariant 3). Every query run here that touches tenant tables names its tenant(s)
// explicitly.
package platformdb

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
)

// Open opens the platform pool. It refuses a role that does not bypass RLS (the app password by mistake would make
// every admin screen silently empty).
func Open(ctx context.Context, url config.Secret, o db.Options) (*pgxpool.Pool, error) {
	return db.Open(ctx, url, o, true)
}

// InPlatform runs fn in one transaction on the platform pool. Build queries with platformq.New(tx).
func InPlatform(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{}, fn)
}

// InPlatformReadOnly is InPlatform in a READ ONLY transaction: Postgres itself rejects any write. /api/admin GET
// handlers use it, so a read screen can't change a school even by mistake (BYPASSRLS makes that matter more).
func InPlatformReadOnly(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, fn)
}

// Listen holds one platform-pool connection LISTENing on l.Channel until ctx ends, as db.Tenants.Listen does for
// the app pool (reconnect with backoff; the connection is taken out of the pool for good).
func Listen(ctx context.Context, pool *pgxpool.Pool, l db.Listener) error {
	return db.ListenPool(ctx, pool, l)
}
