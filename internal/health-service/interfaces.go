package healthservice

import "context"

type db interface {
	Ping(ctx context.Context) error
}
