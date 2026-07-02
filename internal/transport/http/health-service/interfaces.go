package healthservice

import (
	"context"
)

type healthService interface {
	HealthCheck(ctx context.Context) error
	ReadinessCheck(ctx context.Context) error
}
