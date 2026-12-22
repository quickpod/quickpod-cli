# The hosted MCP endpoint: `quickpod mcp serve` and nothing else in the image.
# Build from the repository root:  docker build -f deploy/mcp/Dockerfile -t quickpod-mcp .
FROM golang:1.26-bookworm AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X quickpod-cli/internal/version.Version=${VERSION}" -o /quickpod .

# No shell, no package manager, no files but the program and the public CA
# list it needs to check the API's certificate. Not root. (An empty base
# instead of a distroless one: the build box may pull from Docker Hub only.)
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /quickpod /quickpod
USER 65532:65532
EXPOSE 8765
ENTRYPOINT ["/quickpod", "mcp", "serve"]
CMD ["--listen", "0.0.0.0:8765"]
