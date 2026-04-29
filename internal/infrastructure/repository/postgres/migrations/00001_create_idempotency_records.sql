-- +goose Up
CREATE TABLE idempotency_records (
    namespace   TEXT        NOT NULL,
    name        TEXT        NOT NULL,
    fingerprint TEXT        NOT NULL,
    status      TEXT        NOT NULL,
    response    BYTEA,
    created_at  TIMESTAMPTZ NOT NULL,
    version     INT         NOT NULL,
    PRIMARY KEY (namespace, name)
);

-- +goose Down
DROP TABLE idempotency_records;
