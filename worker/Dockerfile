# Build context: worker/. The checked-in console is embedded in the Go binary.
FROM golang:1.27.4-bookworm AS build
WORKDIR /src
COPY go.mod *.go ./
COPY console/dist/ ./console/dist/
RUN CGO_ENABLED=0 GOTOOLCHAIN=local go build -mod=readonly -trimpath -buildvcs=false -o /out/nfm-media-worker .

FROM ubuntu:24.04 AS runtime
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        ca-certificates ffmpeg util-linux \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /usr/share/nfm-media \
    && ffmpeg -version | awk 'NR == 1 {print $3}' > /usr/share/nfm-media/tool-versions \
    && ffprobe -version | awk 'NR == 1 {print $3}' >> /usr/share/nfm-media/tool-versions \
    && taskset --version | awk '{print $NF}' >> /usr/share/nfm-media/tool-versions \
    && test "$(wc -l < /usr/share/nfm-media/tool-versions)" = 3 \
    && dpkg-query -W ffmpeg util-linux > /usr/share/nfm-media/packages \
    && ffmpeg -L > /usr/share/nfm-media/ffmpeg-license 2>&1
COPY --from=build /out/nfm-media-worker /usr/local/bin/
COPY deploy/container.json /etc/nfm-media/config.json
USER 10001:10001
ENV NFM_API_KEY_FILE=/run/secrets/nfm-node
ENTRYPOINT ["/usr/local/bin/nfm-media-worker"]
CMD ["run", "-config", "/etc/nfm-media/config.json"]
