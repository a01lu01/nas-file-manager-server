FROM golang:1.27.4 AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party ./third_party
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY scripts/docker-notices.sh /tools/docker-notices.sh
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG BUILD_REVISION=source-build
ARG BUILD_NUMBER=1
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} GOAMD64=v1 go build -trimpath -buildvcs=false -ldflags="-s -w -X github.com/a01lu01/nas-file-manager-server/internal/server.BuildRevision=${BUILD_REVISION} -X github.com/a01lu01/nas-file-manager-server/internal/server.BuildNumber=${BUILD_NUMBER}" -o /nfm-server ./cmd/nfm-server
RUN mkdir -p /runtime/var/lib/nfm /runtime/etc/nfm /runtime/srv/nfm-files && chown 65532:65532 /runtime/var/lib/nfm
RUN TARGETOS=${TARGETOS} TARGETARCH=${TARGETARCH} sh /tools/docker-notices.sh
RUN cp internal/webui/dist/THIRD-PARTY-NOTICES.txt /runtime/usr/share/licenses/nfm-server/web-THIRD-PARTY-NOTICES.txt

FROM scratch
COPY --from=build /runtime/ /
COPY --from=build /nfm-server /nfm-server
USER 65532:65532
EXPOSE 8787
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/nfm-server", "healthcheck"]
ENTRYPOINT ["/nfm-server"]
CMD ["-config", "/etc/nfm/config.json"]
