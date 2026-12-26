# Development

If you want to contribute to traQ, then follow this section.

## Requirements

- git
- [mise](https://mise.jdx.dev/)

Install Docker with the Compose plugin (`docker compose`) for the full stack.
The standalone API and tests use these tools on each platform.

- **Windows** — PowerShell 7.2 or later and
  [WSL Containers](https://learn.microsoft.com/en-us/windows/wsl/tutorials/wsl-containers).
- **Linux and macOS** — Bash and Docker.

The Go race detector also requires a C compiler for tests. On Windows, install
MinGW-w64 or another compatible compiler and make sure `gcc` is on PATH.

## Set up with mise

Use mise to install Go, wire, mockgen, and golangci-lint at the versions
specified in [`mise.toml`](../mise.toml).

```sh
mise trust
mise install
mise run init
```

The `init` task downloads Go module dependencies. Run `mise run help` to list
the available tasks.

## Run the local server

Choose one of the following modes. Both use port 3000, so stop one before
starting the other. Each mode keeps its own database and file storage.

### Full stack

Run `mise run up` to build and start the Docker Compose stack with the web UI
and search. Open `http://localhost:3000` and sign in with `traq` as both the
username and password. Run `mise run up` again to rebuild after code changes.
Stop the stack with `mise run down`.

The stack also exposes these services.

- Adminer at `http://localhost:3001`.
- traQ pprof at `http://localhost:6060`.
- MariaDB on port `3002/tcp` with username `root`, password `password`, and
  database `traq`.

### Standalone API

Run `mise run serve` to start a dedicated MariaDB container and run the Go API
in the foreground. Open `http://localhost:3000/api/ping` to check that it
returns `OK`. In this mode, `GET /` returns `404 Not Found`.

Press Ctrl+C to stop the API. MariaDB stays running for faster restarts.
Run `mise run stop-dev-db` to stop MariaDB. The next run reuses the database
volume and files in `dev/data/serve/storage`.

## Remove development data

- **Full stack** — Run `mise run down -- --volumes` to remove the Compose volumes.
- **Standalone API** — Stop the API with Ctrl+C, run `mise run stop-dev-db`, delete
  `dev/data/serve/storage`, and remove the database volume using the command
  for your container runtime.
  - Windows — `wslc volume rm traq-wslc-dev-db`
  - Linux and macOS — `docker volume rm traq-serve-db`

## Run tests

### Windows

Run `mise run test` to run the Go test suite with the race detector. It creates
a fresh MariaDB and RustFS for each run and removes both containers afterward.

### Linux and macOS

1. Run `mise run up-test-db` to start the test database and wait until it is
   ready.
2. Run `mise run test`.
3. Run `mise run rm-test-db` when you are done with the test database.

To run just the RustFS storage tests, use `mise exec -- go test ./utils/storage`
with Docker running.

## Build the executable

### Windows

Run `mise exec -- go build -o traQ.exe .`.

### Linux and macOS

Run `mise run traQ`.

## Regenerate Go code

Run `mise run gogen` to regenerate Wire and gomock files.

## Run linters

The Go linter uses [golangci-lint](https://github.com/golangci/golangci-lint).
The Swagger linter runs [Spectral](https://github.com/stoplightio/spectral)
through Docker.

### Windows

Run `mise run golangci-lint` in PowerShell. For Swagger lint, run
`mise run swagger-lint` in a WSL distribution with mise and Docker configured.

### Linux and macOS

Run `mise run lint` for both linters. To run them individually, use
`mise run golangci-lint` or `mise run swagger-lint`.

## Generate and lint database schema docs

If your changelist alters the database schema, update the descriptions in
`.tbls.yml` and regenerate the docs with [tbls](https://github.com/k1LoW/tbls).
The mise tasks run tbls through Docker with host networking. If you use Docker
Desktop, use version 4.34 or later and turn on **Enable host networking** under
**Settings > Resources > Network**.

### Windows

Run the schema tasks in a WSL distribution with mise and Docker configured.

### Linux and macOS

Run the schema tasks from your development shell with Docker running.

### Regenerate and lint the schema

1. Run `mise run up-test-db` to start the test database and wait until it is
   ready.
2. Run `mise run db-gen-docs` to regenerate the docs.
3. Run `mise run db-lint` to lint the schema.

## S3 storage with Docker Compose

The Docker Compose stack starts RustFS and creates the `traq` bucket with
the development credentials in `compose.yaml`. The S3 endpoint is
`http://localhost:9000` (`http://s3:9000` inside Compose), the web console is
`http://localhost:9001`, and the region is `ap-northeast-1`. Persistent data
is stored in the `rustfs` volume.

### Existing MinIO data

The old MinIO `s3` volume cannot be reused by RustFS. Complete the copy before
replacing the old MinIO deployment with this revision:

1. In the old revision, stop only the backend (`docker compose stop backend`) and
   back up the database and MinIO `s3` volume. Keep MinIO running as the source.
2. Provision RustFS at a separate endpoint and create its `traq` bucket.
3. Configure [rclone S3 remotes](https://rclone.org/s3/) named `old-minio` and
   `rustfs` with their explicit endpoints and region `ap-northeast-1`. Use S3
   provider `Minio` for `old-minio` and `Other` for `rustfs`, and set
   `force_path_style = true` for the RustFS remote.
4. Run `rclone copy old-minio:traq rustfs:traq --metadata`, followed by
   `rclone check old-minio:traq rustfs:traq --download` to verify object contents.
5. Export metadata with `rclone lsjson old-minio:traq --recursive --metadata` and
   `rclone lsjson rustfs:traq --recursive --metadata`, then compare each object's
   `Path`, `MimeType`, and the `content-type` and `content-disposition` entries in
   `Metadata`.
6. After verification succeeds, deploy this revision, point traQ at RustFS, start
   the backend, and check existing attachments. Keep the MinIO backup until the
   migration is confirmed.
