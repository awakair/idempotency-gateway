//go:build unit

package healthservice_test

import (
	"context"
	"errors"
	"testing"

	healthservice "idempotency-gateway/internal/health-service"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestHealthService(t *testing.T) {
	t.Run("health check always returns nil", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		db := NewMockdb(ctrl)
		service := healthservice.New(db)

		err := service.HealthCheck(context.Background())

		require.NoError(t, err)
	})

	t.Run("readiness check delegates to db ping", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		db := NewMockdb(ctrl)
		service := healthservice.New(db)

		db.EXPECT().Ping(gomock.Any()).Return(nil)

		err := service.ReadinessCheck(context.Background())

		require.NoError(t, err)
	})

	t.Run("readiness check returns db ping error", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		expectedErr := errors.New("db unavailable")
		db := NewMockdb(ctrl)
		service := healthservice.New(db)

		db.EXPECT().Ping(gomock.Any()).Return(expectedErr)

		err := service.ReadinessCheck(context.Background())

		require.ErrorIs(t, err, expectedErr)
	})
}
