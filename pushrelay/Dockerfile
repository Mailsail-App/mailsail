# Build from the repository root: docker build -f pushrelay/Dockerfile .
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w" -o /out/pushrelay ./pushrelay/cmd/pushrelay

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/pushrelay /usr/local/bin/pushrelay
ENV PUSHRELAY_ADDR=:8090
EXPOSE 8090
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/pushrelay"]
