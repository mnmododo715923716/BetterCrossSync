FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod *.go ./
ENV CGO_ENABLED=0
RUN go test ./...
ARG TARGETOS TARGETARCH
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /relay . \
    && mkdir -p /state && chown 65532:65532 /state && chmod 0700 /state

FROM scratch
COPY --from=build /relay /relay
COPY --from=build --chown=65532:65532 /state /state
USER 65532:65532
VOLUME ["/state"]
EXPOSE 45678/tcp
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/relay","healthcheck"]
ENTRYPOINT ["/relay"]
