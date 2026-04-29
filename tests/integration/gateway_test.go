package integration_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"time"

	tcnetwork "github.com/testcontainers/testcontainers-go/network"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/modules/redis"
	"github.com/testcontainers/testcontainers-go/wait"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"idempotency-gateway/tests/integration/testenv/config"
	"idempotency-gateway/tests/integration/testenv/rootdir"
)

var _ = Describe("Gateway environment", Ordered, func() {
	var (
		ctx        context.Context
		cancel     context.CancelFunc
		net        *testcontainers.DockerNetwork
		postgresC  *postgres.PostgresContainer
		redisC     *redis.RedisContainer
		upstreamC  testcontainers.Container
		migratorC  testcontainers.Container
		gatewayC   testcontainers.Container
		gatewayURL string
	)

	BeforeAll(func() {
		ctx, cancel = context.WithTimeout(context.Background(), 10*time.Minute)

		root := rootdir.Get()

		By("Creating a shared Docker network")
		var err error
		net, err = tcnetwork.New(ctx)
		Expect(err).NotTo(HaveOccurred(), "failed to create docker network")

		By("Starting PostgreSQL container")
		postgresC, err = postgres.Run(ctx,
			"postgres:16-alpine",
			postgres.WithDatabase("idempotency"),
			postgres.WithUsername("gateway"),
			postgres.WithPassword("gateway"),
			testcontainers.WithWaitStrategy(
				wait.ForLog("database system is ready to accept connections").
					WithOccurrence(2).
					WithStartupTimeout(60*time.Second),
			),
			tcnetwork.WithNetwork([]string{"postgres"}, net),
		)
		Expect(err).NotTo(HaveOccurred(), "failed to start postgres container")

		By("Starting Redis container")
		redisC, err = redis.Run(ctx,
			"redis:7-alpine",
			testcontainers.WithWaitStrategy(
				wait.ForLog("Ready to accept connections").
					WithStartupTimeout(60*time.Second),
			),
			tcnetwork.WithNetwork([]string{"redis"}, net),
		)
		Expect(err).NotTo(HaveOccurred(), "failed to start redis container")

		By("Starting upstream container")
		upstreamC, err = testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			ContainerRequest: testcontainers.ContainerRequest{
				FromDockerfile: testcontainers.FromDockerfile{
					Context:    filepath.Join(root, "tests", "integration", "upstream"),
					Dockerfile: "Dockerfile",
				},
				ExposedPorts: []string{"8000/tcp"},
				Networks:     []string{net.Name},
				NetworkAliases: map[string][]string{
					net.Name: {"upstream"},
				},
				WaitingFor: wait.ForHTTP("/health").
					WithPort("8000/tcp").
					WithStartupTimeout(60 * time.Second),
			},
			Started: true,
		})
		Expect(err).NotTo(HaveOccurred(), "failed to start upstream container")

		By("Rendering gateway config")
		cfgData, err := config.Render(
			config.WithPostgres("postgres", 5432),
			config.WithRedis("redis", 6379),
			config.WithUpstream("upstream", 8000),
		)
		Expect(err).NotTo(HaveOccurred(), "failed to render gateway config")

		By("Running DB migrations")
		migratorC, err = testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			ContainerRequest: testcontainers.ContainerRequest{
				FromDockerfile: testcontainers.FromDockerfile{
					Context:    root,
					Dockerfile: "package/migrator/Dockerfile",
				},
				Networks: []string{net.Name},
				Files: []testcontainers.ContainerFile{
					{
						Reader:            bytes.NewReader(cfgData),
						ContainerFilePath: "/config.yaml",
						FileMode:          0o644,
					},
				},
				Cmd:        []string{"--config", "/config.yaml", "up"},
				WaitingFor: wait.ForExit().WithExitTimeout(60 * time.Second),
			},
			Started: true,
		})
		Expect(err).NotTo(HaveOccurred(), "failed to run migrator container")

		By("Starting gateway container")
		gatewayC, err = testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			ContainerRequest: testcontainers.ContainerRequest{
				FromDockerfile: testcontainers.FromDockerfile{
					Context:    root,
					Dockerfile: "package/gateway/Dockerfile",
				},
				ExposedPorts: []string{"8080/tcp"},
				Networks:     []string{net.Name},
				NetworkAliases: map[string][]string{
					net.Name: {"gateway"},
				},
				Files: []testcontainers.ContainerFile{
					{
						Reader:            bytes.NewReader(cfgData),
						ContainerFilePath: "/config.yaml",
						FileMode:          0o644,
					},
				},
				Cmd: []string{"--config", "/config.yaml"},
				WaitingFor: wait.ForHTTP("/readyz").
					WithPort("8080/tcp").
					WithStartupTimeout(60 * time.Second),
			},
			Started: true,
		})
		Expect(err).NotTo(HaveOccurred(), "failed to start gateway container")

		By("Resolving gateway address")
		gatewayHost, err := gatewayC.Host(ctx)
		Expect(err).NotTo(HaveOccurred(), "failed to get gateway host")
		gatewayPort, err := gatewayC.MappedPort(ctx, "8080")
		Expect(err).NotTo(HaveOccurred(), "failed to get gateway port")
		gatewayURL = fmt.Sprintf("http://%s:%s", gatewayHost, gatewayPort.Port())
	})

	AfterAll(func() {
		for _, c := range []testcontainers.Container{gatewayC, migratorC, upstreamC, redisC, postgresC} {
			if c != nil {
				_ = c.Terminate(ctx)
			}
		}
		if net != nil {
			_ = net.Remove(ctx)
		}
		cancel()
	})

	It("has a running environment", func() {
		resp, err := http.Get(gatewayURL + "/healthz")
		Expect(err).NotTo(HaveOccurred())
		resp.Body.Close()
		Expect(resp.StatusCode).To(Equal(http.StatusOK))
	})
})
