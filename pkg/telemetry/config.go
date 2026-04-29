package telemetry

import validation "github.com/go-ozzo/ozzo-validation"

type Config struct {
	ServiceName string        `yaml:"service_name"`
	Tracing     TracingConfig `yaml:"tracing"`
	Metrics     MetricsConfig `yaml:"metrics"`
	Logging     LoggingConfig `yaml:"logging"`
}

func (c Config) Validate() error {
	return validation.ValidateStruct(&c,
		validation.Field(&c.ServiceName, validation.Required),
		validation.Field(&c.Tracing),
		validation.Field(&c.Metrics),
		validation.Field(&c.Logging),
	)
}

type TracingConfig struct {
	Exporter ExporterConfig `yaml:"exporter"`
}

func (t TracingConfig) Validate() error {
	return validation.ValidateStruct(&t,
		validation.Field(&t.Exporter),
	)
}

type MetricsConfig struct {
	Exporter ExporterConfig `yaml:"exporter"`
}

func (m MetricsConfig) Validate() error {
	return validation.ValidateStruct(&m,
		validation.Field(&m.Exporter),
	)
}

type LoggingConfig struct {
	Level    string         `yaml:"level"`
	Exporter ExporterConfig `yaml:"exporter"`
}

func (l LoggingConfig) Validate() error {
	return validation.ValidateStruct(&l,
		validation.Field(&l.Level, validation.Required, validation.In("debug", "info", "warn", "error")),
		validation.Field(&l.Exporter),
	)
}

type ExporterConfig struct {
	Type string             `yaml:"type"`
	OTLP OTLPExporterConfig `yaml:"otlp"`
	File FileExporterConfig `yaml:"file"`
}

func (e ExporterConfig) Validate() error {
	return validation.ValidateStruct(&e,
		validation.Field(&e.Type, validation.Required, validation.In("noop", "stdout", "file", "otlp")),
	)
}

type OTLPExporterConfig struct {
	Endpoint string `yaml:"endpoint"`
}

type FileExporterConfig struct {
	Path string `yaml:"path"`
}
