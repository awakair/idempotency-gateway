package healthservice

import "context"

type healthService struct {
	db db
}

func New(db db) *healthService {
	return &healthService{db: db}
}

func (s *healthService) HealthCheck(_ context.Context) error {
	return nil
}

func (s *healthService) ReadinessCheck(ctx context.Context) error {
	// Gateway will work without Redis. It also does not need an upstream service working.
	return s.db.Ping(ctx)
}
