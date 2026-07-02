package config

import (
	"time"

	"idempotency-gateway/pkg/telemetry"

	validation "github.com/go-ozzo/ozzo-validation"
)

type Config struct {
	HTTP               HTTPConfig               `yaml:"http"`
	IdempotencyService IdempotencyServiceConfig `yaml:"idempotency_service"`
	Postgres           PostgresConfig           `yaml:"postgres"`
	Redis              RedisConfig              `yaml:"redis"`
	Telemetry          telemetry.Config         `yaml:"telemetry"`
	ShutdownTimeout    time.Duration            `yaml:"shutdown_timeout"`
}

// Validate checks the validity of the config for completeness and correctness
// of the data schema in order to instantly receive a clear error message.
// Business rules should not be checked here,
// it is the responsibility of the config consumers.
func (c Config) Validate() error {
	return validation.ValidateStruct(&c,
		validation.Field(&c.HTTP),
		validation.Field(&c.IdempotencyService),
		validation.Field(&c.Postgres),
		validation.Field(&c.Redis),
		validation.Field(&c.Telemetry),
		validation.Field(&c.ShutdownTimeout, validation.Required),
	)
}

type HTTPConfig struct {
	Addr        string `yaml:"addr"`
	HealthAddr  string `yaml:"health_addr"`
	UpstreamURL string `yaml:"upstream_url"`
}

func (h HTTPConfig) Validate() error {
	return validation.ValidateStruct(&h,
		validation.Field(&h.Addr, validation.Required),
		validation.Field(&h.HealthAddr, validation.Required),
		validation.Field(&h.UpstreamURL, validation.Required),
	)
}

type IdempotencyServiceConfig struct {
	BaseTimeout time.Duration `yaml:"base_timeout"`
	CacheTTL    time.Duration `yaml:"cache_ttl"`
}

func (e IdempotencyServiceConfig) Validate() error {
	return validation.ValidateStruct(&e,
		validation.Field(&e.BaseTimeout, validation.Required),
		validation.Field(&e.CacheTTL, validation.Required),
	)
}

type PostgresConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	DBName   string `yaml:"dbname"`
	SSLMode  string `yaml:"sslmode"`
}

func (p PostgresConfig) Validate() error {
	return validation.ValidateStruct(&p,
		validation.Field(&p.Host, validation.Required),
		validation.Field(&p.User, validation.Required),
		validation.Field(&p.DBName, validation.Required),
	)
}

type RedisConfig struct {
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
}

func (r RedisConfig) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.Addr, validation.Required),
	)
}
