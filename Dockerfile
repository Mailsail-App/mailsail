# Both build stages run on the builder's native platform and cross-compile,
# so multi-arch builds need no emulation.

FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
RUN npm install --global pnpm@12.11.2
COPY web/package.json web/pnpm-lock.yaml ./
RUN --mount=type=cache,target=/root/.local/share/pnpm/store pnpm install --frozen-lockfile
COPY web/ ./
# Vite writes to ../internal/webui/dist, i.e. /src/internal/webui/dist.
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /src/internal/webui/dist ./internal/webui/dist
ARG TARGETOS TARGETARCH
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -tags embedweb \
      -ldflags "-s -w -X github.com/mailsail-app/mailsail/internal/version.Version=$VERSION" \
      -o /out/mailsail ./cmd/mailsail
# Volume mount points; ownership is fixed up in the final stage.
RUN mkdir -p /out/data /out/secrets

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/mailsail /usr/local/bin/mailsail
# A fresh named volume inherits the ownership of its mount point, so the
# non-root user can write to /data and /secrets.
COPY --from=build --chown=65532:65532 /out/data /data
COPY --from=build --chown=65532:65532 /out/secrets /secrets
ENV MAILSAIL_HTTP_ADDR=:8080 \
    MAILSAIL_STORAGE_KIND=local \
    MAILSAIL_STORAGE_LOCAL_PATH=/data/blobs
EXPOSE 8080 2525
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/mailsail"]
CMD ["serve"]
