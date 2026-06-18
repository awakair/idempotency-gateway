package logconsumer

import (
	"fmt"
	"io"

	"github.com/testcontainers/testcontainers-go"
)

type ginkgoWriter struct {
	prefix string
	w      io.Writer
}

func New(prefix string, w io.Writer) testcontainers.LogConsumer {
	return &ginkgoWriter{prefix: prefix, w: w}
}

func (c *ginkgoWriter) Accept(log testcontainers.Log) {
	fmt.Fprintf(c.w, "[%s] %s", c.prefix, log.Content)
}
