//go:build acceptance

package acceptance_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"time"

	"github.com/go-resty/resty/v2"
	tcnetwork "github.com/testcontainers/testcontainers-go/network"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/modules/redis"
	"github.com/testcontainers/testcontainers-go/wait"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"idempotency-gateway/tests/acceptance/testenv/config"
	"idempotency-gateway/tests/acceptance/testenv/logconsumer"
	"idempotency-gateway/tests/acceptance/testenv/rootdir"
)

type redisMode struct {
	killRedis bool
}

var _ = DescribeTableSubtree("Idempotency gateway tests",
	func(mode redisMode) {
		var (
			ctx       context.Context
			cancel    context.CancelFunc
			net       *testcontainers.DockerNetwork
			postgresC *postgres.PostgresContainer
			redisC    *redis.RedisContainer
			upstreamC testcontainers.Container
			migratorC testcontainers.Container
			gatewayC     testcontainers.Container
			client       *resty.Client
			healthClient *resty.Client
		)

		BeforeEach(func() {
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
						Context:    filepath.Join(root, "tests", "acceptance", "upstream"),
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
			migratorState, err := migratorC.State(ctx)
			Expect(err).NotTo(HaveOccurred(), "failed to get migrator container state")
			Expect(migratorState.ExitCode).To(Equal(0), "migrator exited with non-zero exit code")

			By("Starting gateway container")
			gatewayC, err = testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
				ContainerRequest: testcontainers.ContainerRequest{
					FromDockerfile: testcontainers.FromDockerfile{
						Context:    root,
						Dockerfile: "package/gateway/Dockerfile",
					},
					ExposedPorts: []string{"8080/tcp", "8081/tcp"},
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
						WithPort("8081/tcp").
						WithStartupTimeout(60 * time.Second),
					LogConsumerCfg: &testcontainers.LogConsumerConfig{
						Consumers: []testcontainers.LogConsumer{logconsumer.New("gateway", GinkgoWriter)},
					},
				},
				Started: true,
			})
			Expect(err).NotTo(HaveOccurred(), "failed to start gateway container")

			if mode.killRedis {
				By("Killing Redis container")
				Expect(redisC.Terminate(ctx)).To(Succeed())
				redisC = nil
			}

			By("Resolving gateway address")
			gatewayHost, err := gatewayC.Host(ctx)
			Expect(err).NotTo(HaveOccurred(), "failed to get gateway host")
			gatewayPort, err := gatewayC.MappedPort(ctx, "8080")
			Expect(err).NotTo(HaveOccurred(), "failed to get gateway port")
			gatewayURL := fmt.Sprintf("http://%s:%s", gatewayHost, gatewayPort.Port())

			client = resty.New().SetBaseURL(gatewayURL)

			gatewayHealthPort, err := gatewayC.MappedPort(ctx, "8081")
			Expect(err).NotTo(HaveOccurred(), "failed to get gateway health port")
			gatewayHealthURL := fmt.Sprintf("http://%s:%s", gatewayHost, gatewayHealthPort.Port())

			healthClient = resty.New().SetBaseURL(gatewayHealthURL)
		})

		AfterEach(func() {
			if gatewayC != nil {
				Expect(gatewayC.Terminate(ctx)).To(Succeed())
			}
			if migratorC != nil {
				Expect(migratorC.Terminate(ctx)).To(Succeed())
			}
			if upstreamC != nil {
				Expect(upstreamC.Terminate(ctx)).To(Succeed())
			}
			if redisC != nil {
				Expect(redisC.Terminate(ctx)).To(Succeed())
			}
			if postgresC != nil {
				Expect(postgresC.Terminate(ctx)).To(Succeed())
			}
			if net != nil {
				Expect(net.Remove(ctx)).To(Succeed())
			}
			cancel()
		})

		It("has a running environment", func() {
			resp, err := healthClient.R().SetContext(ctx).Get("/healthz")
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode()).To(Equal(http.StatusOK))
		})

		It("reports readiness based on critical infrastructure only", func() {
			resp, err := healthClient.R().SetContext(ctx).Get("/readyz")
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode()).To(Equal(http.StatusOK))

			if redisC != nil {
				Expect(redisC.Terminate(ctx)).To(Succeed())
				redisC = nil
			}
			Expect(upstreamC.Terminate(ctx)).To(Succeed())
			upstreamC = nil

			Consistently(func(g Gomega) {
				resp, err := healthClient.R().SetContext(ctx).Get("/readyz")
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(resp.StatusCode()).To(Equal(http.StatusOK))
			}, 5*time.Second, 500*time.Millisecond).Should(Succeed())

			Expect(postgresC.Terminate(ctx)).To(Succeed())
			postgresC = nil

			Eventually(func(g Gomega) {
				resp, err := healthClient.R().SetContext(ctx).Get("/readyz")
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(resp.StatusCode()).To(BeNumerically(">=", http.StatusBadRequest))
			}, 30*time.Second, 500*time.Millisecond).Should(Succeed())
		})

		It("forwards http requests to upstream", func() {
			type response struct {
				Count int `json:"count"`
			}

			var result response
			resp, err := client.R().
				SetContext(ctx).
				SetHeader("X-Custom-Header", "custom-value").
				SetBody(map[string]string{"key": "test"}).
				SetResult(&result).
				Post("/any/path")

			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode()).To(Equal(http.StatusOK))
			Expect(result.Count).To(Equal(1))
			Expect(resp.Header().Get("X-Count")).To(Equal("1"))
			Expect(resp.Header().Get("Repeated-X-Custom-Header")).To(Equal("custom-value"))
		})

		It("does not deduplicate http requests without idempotency key", func() {
			type response struct {
				Count int `json:"count"`
			}

			var first response
			firstResp, err := client.R().
				SetContext(ctx).
				SetHeader("X-Custom-Header", "custom-value-1").
				SetBody(map[string]string{"key": "test"}).
				SetResult(&first).
				Post("/any/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(firstResp.StatusCode()).To(Equal(http.StatusOK))
			Expect(firstResp.Header().Get("Repeated-X-Custom-Header")).To(Equal("custom-value-1"))

			var second response
			secondResp, err := client.R().
				SetContext(ctx).
				SetHeader("X-Custom-Header", "custom-value-2").
				SetBody(map[string]string{"key": "test"}).
				SetResult(&second).
				Post("/any/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(secondResp.StatusCode()).To(Equal(http.StatusOK))
			Expect(secondResp.Header().Get("Repeated-X-Custom-Header")).To(Equal("custom-value-2"))

			Expect(first.Count).To(Equal(1))
			Expect(firstResp.Header().Get("X-Count")).To(Equal("1"))
			Expect(second.Count).To(Equal(first.Count + 1))
			Expect(secondResp.Header().Get("X-Count")).To(Equal("2"))
		})

		It("deduplicates http requests with idempotency key", func() {
			type response struct {
				Count int `json:"count"`
			}

			var first response
			firstResp, err := client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "my-key").
				SetHeader("X-Custom-Header", "custom-value-1").
				SetBody(map[string]string{"key": "test"}).
				SetResult(&first).
				Post("/any/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(firstResp.StatusCode()).To(Equal(http.StatusOK))
			Expect(firstResp.Header().Get("Repeated-X-Custom-Header")).To(Equal("custom-value-1"))

			var second response
			secondResp, err := client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "my-key").
				SetHeader("X-Custom-Header", "custom-value-1").
				SetBody(map[string]string{"key": "test"}).
				SetResult(&second).
				Post("/any/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(secondResp.StatusCode()).To(Equal(http.StatusOK))
			Expect(secondResp.Header().Get("Repeated-X-Custom-Header")).To(Equal("custom-value-1"))

			Expect(first.Count).To(Equal(1))
			Expect(firstResp.Header().Get("X-Count")).To(Equal("1"))
			Expect(second.Count).To(Equal(first.Count))
			Expect(secondResp.Header().Get("X-Count")).To(Equal("1"))
		})

		It("does not forward idempotency header to upstream", func() {
			resp, err := client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "forwarding-check-key").
				SetBody(map[string]string{"key": "test"}).
				Post("/any/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode()).To(Equal(http.StatusOK))

			Expect(resp.Header().Get("Repeated-Idempotency-Key")).To(BeEmpty())
		})

		It("does not store state in memory", func() {
			type response struct {
				Count int `json:"count"`
			}

			var first response
			firstResp, err := client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "restart-key").
				SetHeader("X-Custom-Header", "custom-value").
				SetBody(map[string]string{"key": "test"}).
				SetResult(&first).
				Post("/any/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(firstResp.StatusCode()).To(Equal(http.StatusOK))
			Expect(first.Count).To(Equal(1))
			Expect(firstResp.Header().Get("X-Count")).To(Equal("1"))

			Expect(gatewayC.Stop(ctx, nil)).To(Succeed())
			Expect(gatewayC.Start(ctx)).To(Succeed())

			gatewayHost, err := gatewayC.Host(ctx)
			Expect(err).NotTo(HaveOccurred())
			gatewayPort, err := gatewayC.MappedPort(ctx, "8080")
			Expect(err).NotTo(HaveOccurred())
			gatewayURL := fmt.Sprintf("http://%s:%s", gatewayHost, gatewayPort.Port())
			client = resty.New().SetBaseURL(gatewayURL)

			gatewayHealthPort, err := gatewayC.MappedPort(ctx, "8081")
			Expect(err).NotTo(HaveOccurred())
			gatewayHealthURL := fmt.Sprintf("http://%s:%s", gatewayHost, gatewayHealthPort.Port())
			healthClient = resty.New().SetBaseURL(gatewayHealthURL)

			Eventually(func(g Gomega) {
				resp, err := healthClient.R().SetContext(ctx).Get("/readyz")
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(resp.StatusCode()).To(Equal(http.StatusOK))
			}, 30*time.Second, 500*time.Millisecond).Should(Succeed())

			var second response
			secondResp, err := client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "restart-key").
				SetHeader("X-Custom-Header", "custom-value").
				SetBody(map[string]string{"key": "test"}).
				SetResult(&second).
				Post("/any/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(secondResp.StatusCode()).To(Equal(http.StatusOK))
			Expect(second.Count).To(Equal(first.Count))
			Expect(secondResp.Header().Get("X-Count")).To(Equal("1"))
		})

		It("does not allow different http requests with same idempotency-key", func() {
			resp, err := client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "conflict-key").
				SetHeader("X-Custom-Header", "original-value").
				SetBody(map[string]string{"key": "original-body"}).
				Post("/original/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode()).To(Equal(http.StatusOK), "initial request should succeed")

			resp, err = client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "conflict-key").
				SetHeader("X-Custom-Header", "original-value").
				SetBody(map[string]string{"key": "different-body"}).
				Post("/original/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode()).To(Equal(http.StatusUnprocessableEntity), "request with different body should be rejected")

			resp, err = client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "conflict-key").
				SetHeader("X-Custom-Header", "different-value").
				SetBody(map[string]string{"key": "original-body"}).
				Post("/original/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode()).To(Equal(http.StatusUnprocessableEntity), "request with different header should be rejected")

			resp, err = client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "conflict-key").
				SetHeader("X-Custom-Header", "original-value").
				SetBody(map[string]string{"key": "original-body"}).
				Post("/different/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode()).To(Equal(http.StatusUnprocessableEntity), "request with different URL path should be rejected")

			resp, err = client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "conflict-key").
				SetHeader("X-Custom-Header", "original-value").
				SetBody(map[string]string{"key": "original-body"}).
				Put("/original/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode()).To(Equal(http.StatusUnprocessableEntity), "request with different HTTP method should be rejected")

			resp, err = client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "conflict-key").
				SetHeader("X-Custom-Header", "original-value").
				SetBody(map[string]string{"key": "original-body"}).
				Post("/original/path?query=different")
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode()).To(Equal(http.StatusUnprocessableEntity), "request with different query parameters should be rejected")
		})

		It("returns bad gateway when upstream is down", func() {
			Expect(upstreamC.Terminate(ctx)).To(Succeed())
			upstreamC = nil

			resp, err := client.R().
				SetContext(ctx).
				SetHeader("Idempotency-Key", "upstream-down-key").
				SetBody(map[string]string{"key": "test"}).
				Post("/any/path")
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode()).To(Equal(http.StatusBadGateway))
		})
	},
	Entry("with alive redis", redisMode{killRedis: false}),
	Entry("with dead redis", redisMode{killRedis: true}),
)
