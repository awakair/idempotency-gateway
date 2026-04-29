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
	return s.db.Ping(ctx)
}
