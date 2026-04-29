package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

type migrator struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
}

func NewMigrator(pool *pgxpool.Pool, logger *slog.Logger) *migrator {
	return &migrator{pool: pool, logger: logger}
}

func (m *migrator) withDB(ctx context.Context, proc func(*sql.DB) error) error {
	db := stdlib.OpenDBFromPool(m.pool)
	defer func() {
		if err := db.Close(); err != nil {
			m.logger.ErrorContext(ctx, "failed to close DB", "err", err.Error())
		}
	}()
	return proc(db)
}

func (m *migrator) Migrate(ctx context.Context, path string) error {
	return m.withDB(ctx, func(db *sql.DB) error {
		if err := goose.UpContext(ctx, db, path); err != nil {
			return fmt.Errorf("run migrations: %w", err)
		}
		return nil
	})
}

func (m *migrator) Reset(ctx context.Context, path string) error {
	return m.withDB(ctx, func(db *sql.DB) error {
		if err := goose.DownToContext(ctx, db, path, 0); err != nil {
			return fmt.Errorf("reset migrations: %w", err)
		}
		return nil
	})
}
