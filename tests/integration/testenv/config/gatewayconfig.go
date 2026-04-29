package config

import (
	"bytes"
	_ "embed"
	"fmt"
	"text/template"
)

//go:embed config.yaml.tmpl
var configTemplate []byte

type params struct {
	PostgresHost string
	PostgresPort int
	RedisHost    string
	RedisPort    int
	UpstreamHost string
	UpstreamPort int
}

type Option func(*params)

func WithPostgres(host string, port int) Option {
	return func(p *params) {
		p.PostgresHost = host
		p.PostgresPort = port
	}
}

func WithRedis(host string, port int) Option {
	return func(p *params) {
		p.RedisHost = host
		p.RedisPort = port
	}
}

func WithUpstream(host string, port int) Option {
	return func(p *params) {
		p.UpstreamHost = host
		p.UpstreamPort = port
	}
}

func Render(opts ...Option) ([]byte, error) {
	p := &params{}
	for _, opt := range opts {
		opt(p)
	}

	tmpl, err := template.New("config").Parse(string(configTemplate))
	if err != nil {
		return nil, fmt.Errorf("parse config template: %w", err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, p); err != nil {
		return nil, fmt.Errorf("render config template: %w", err)
	}

	return buf.Bytes(), nil
}
