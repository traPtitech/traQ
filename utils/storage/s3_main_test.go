package storage

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/ory/dockertest/v4"
)

const (
	s3Port      = "9000/tcp"
	bucketName  = "test-bucket"
	s3AccessKey = "GK0123456789abcdef0123456789abcdef"
	s3SecretKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	// Keep the version and digest in sync with compose.yaml.
	rustfsRepository = "rustfs/rustfs"
	rustfsVersion    = "1.0.0"
	rustfsDigest     = "sha256:8cc9801755448b71a786705ce76692c77e14936cccd87cf2fc31842e58f4d1ff"
)

var s3Main s3Tester

func TestMain(m *testing.M) {
	os.Exit(runStorageTests(context.Background(), m))
}

func runStorageTests(ctx context.Context, m *testing.M) (code int) {
	if endpoint := os.Getenv("TRAQ_TEST_S3_ENDPOINT"); endpoint != "" {
		if err := s3Main.setup(ctx, endpoint); err != nil {
			fmt.Println("Unable to initialize the test S3 endpoint:", err)
			return 1
		}

		return m.Run()
	}

	pool, err := dockertest.NewPool(ctx, "")
	if err != nil {
		fmt.Println("Could not connect to docker:", err)
		return 1
	}
	defer func() {
		if err := pool.Close(ctx); err != nil {
			fmt.Println("Could not clean up RustFS:", err)
			code = 1
		}
	}()

	port := network.MustParsePort(s3Port)
	resource, err := pool.Run(ctx, rustfsRepository,
		dockertest.WithTag(rustfsVersion+"@"+rustfsDigest),
		dockertest.WithoutReuse(),
		dockertest.WithEnv([]string{
			"RUSTFS_ACCESS_KEY=" + s3AccessKey,
			"RUSTFS_SECRET_KEY=" + s3SecretKey,
			"RUSTFS_REGION=ap-northeast-1",
			"RUSTFS_CONSOLE_ENABLE=false",
			"RUSTFS_OBS_LOGGER_LEVEL=error",
		}),
		dockertest.WithContainerConfig(func(config *container.Config) {
			config.ExposedPorts = network.PortSet{port: {}}
		}),
		dockertest.WithPortBindings(network.PortMap{
			port: {{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: "0"}},
		}),
		dockertest.WithHostConfig(func(config *container.HostConfig) {
			config.AutoRemove = true
			// RustFS also exposes its console port, but the tests only need the S3 API.
			config.PublishAllPorts = false
		}),
	)
	if err != nil {
		fmt.Println("Could not start RustFS:", err)
		return 1
	}

	endpoint := "http://" + resource.GetHostPort(s3Port)
	if err = pool.Retry(ctx, time.Minute, func() error { return s3Main.setup(ctx, endpoint) }); err != nil {
		fmt.Println("Unable to initialize RustFS:", err)
		return 1
	}

	return m.Run()
}
