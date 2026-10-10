# The buildable image for this service lives in the repository's deployment
# directory, because its build context must be the repository root: the module
# uses a local `replace` for packages/go-contracts, and it must be able to build
# from a clean checkout rather than from a pre-built dist/.
#
#   docker build -f deploy/docker/Dockerfile.manager-go -t mcp-platform/manager-go .
#   docker compose --env-file deploy/docker/.env -f deploy/docker/compose.yaml build manager-go
#
# This file is kept as a pointer so `docker build apps/manager-go` does not look
# like a supported entry point.
FROM gcr.io/distroless/static-debian12:nonroot
COPY dist/manager /manager
USER nonroot:nonroot
ENTRYPOINT ["/manager"]
