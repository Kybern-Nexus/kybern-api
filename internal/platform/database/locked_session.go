package database

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// LockedSession keeps an advisory lock and all its transactions on the same
// PostgreSQL connection. It is valid only inside WithAdvisoryLock's callback.
type LockedSession struct{ connection *pgxpool.Conn }

func (session *LockedSession) WithinTransaction(ctx context.Context, fn func(Transaction) error) error {
	return pgx.BeginFunc(ctx, session.connection, func(tx pgx.Tx) error { return fn(transaction{Tx: tx}) })
}

// WithAdvisoryLock returns acquired=false without waiting when another session
// owns this lock. Closing the physical connection releases the lock even on
// panic, cancellation or transport failure; it cannot leak into the pool.
func (p *Pool) WithAdvisoryLock(ctx context.Context, namespace, key int32, fn func(*LockedSession) error) (acquired bool, err error) {
	connection, err := p.pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer connection.Release()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = connection.Conn().Close(cleanup)
	}()
	if err := connection.QueryRow(ctx, `SELECT pg_try_advisory_lock($1,$2)`, namespace, key).Scan(&acquired); err != nil {
		return false, err
	}
	if !acquired {
		return false, nil
	}
	return true, fn(&LockedSession{connection: connection})
}
