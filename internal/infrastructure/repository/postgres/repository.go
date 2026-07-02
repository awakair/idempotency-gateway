package postgres

import (
	"context"
	"fmt"
	"time"

	"idempotency-gateway/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moznion/go-optional"
)

type repository struct {
	db *pgxpool.Pool
}

func New(db *pgxpool.Pool) *repository {
	return &repository{db: db}
}

func (r *repository) GetOrCreate(ctx context.Context, record domain.Record) (domain.Record, bool, error) {
	type recordWithCreatedDTO struct {
		recordDTO
		Created bool `db:"created"`
	}

	const query = `
		WITH inserted AS (
			INSERT INTO idempotency_records (namespace, name, fingerprint, status, response, created_at, version)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (namespace, name) DO NOTHING
			RETURNING *, true AS created
		)
		SELECT namespace, name, fingerprint, status, response, created_at, version, created
		FROM inserted

		UNION ALL

		SELECT namespace, name, fingerprint, status, response, created_at, version, false AS created
		FROM idempotency_records
		WHERE namespace = $1 AND name = $2
		  AND NOT EXISTS (SELECT 1 FROM inserted)
	`

	rows, err := r.db.Query(ctx, query,
		record.Meta.Key.Namespace,
		record.Meta.Key.Name,
		record.Meta.Fingerprint,
		string(record.Status),
		record.Response.TakeOr(domain.Response{}).RawData,
		record.CreatedAt,
		record.Version,
	)
	if err != nil {
		return domain.Record{}, false, fmt.Errorf("get or create record: %w", err)
	}

	dto, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[recordWithCreatedDTO])
	if err != nil {
		return domain.Record{}, false, fmt.Errorf("get or create record: %w", err)
	}

	return dto.recordDTO.toDomain(), dto.Created, nil
}

func (r *repository) Get(ctx context.Context, key domain.RequestKey) (domain.Record, error) {
	const query = `
		SELECT namespace, name, fingerprint, status, response, created_at, version
		FROM idempotency_records
		WHERE namespace = $1 AND name = $2
	`

	rows, err := r.db.Query(ctx, query, key.Namespace, key.Name)
	if err != nil {
		return domain.Record{}, fmt.Errorf("get record: %w", err)
	}

	dto, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[recordDTO])
	if err != nil {
		return domain.Record{}, fmt.Errorf("get record: %w", err)
	}

	return dto.toDomain(), nil
}

func (r *repository) Update(ctx context.Context, record domain.Record) error {
	const query = `
		UPDATE idempotency_records
		SET
			status   = $1,
			response = $2,
			version  = $5
		WHERE namespace = $3
		  AND name      = $4
		  AND version   = $5 - 1
	`

	tag, err := r.db.Exec(ctx, query,
		string(record.Status),
		record.Response.TakeOr(domain.Response{}).RawData,
		record.Meta.Key.Namespace,
		record.Meta.Key.Name,
		record.Version,
	)
	if err != nil {
		return fmt.Errorf("update record: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrVersionConflict
	}
	return nil
}

type recordDTO struct {
	Namespace   string    `db:"namespace"`
	Name        string    `db:"name"`
	Fingerprint string    `db:"fingerprint"`
	Status      string    `db:"status"`
	Response    []byte    `db:"response"`
	CreatedAt   time.Time `db:"created_at"`
	Version     int       `db:"version"`
}

func (d recordDTO) toDomain() domain.Record {
	record := domain.Record{
		Meta: domain.RequestMeta{
			Key: domain.RequestKey{
				Namespace: d.Namespace,
				Name:      d.Name,
			},
			Fingerprint: d.Fingerprint,
		},
		Status:    domain.Status(d.Status),
		CreatedAt: d.CreatedAt,
		Version:   d.Version,
	}

	if d.Response != nil {
		record.Response = optional.Some(domain.Response{RawData: d.Response})
	} else {
		record.Response = optional.None[domain.Response]()
	}

	return record
}
