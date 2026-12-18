# Glama / registry introspection image. Builds the Linux binary and serves
# MCP over stdio; desktop tools report "unsupported" off Windows, which is
# all an introspection check needs (initialize + tools/list).
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go build-tags.sh ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -tags "$(bash build-tags.sh)" -o /winpod .

FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN useradd --create-home --uid 10001 winpod
COPY --from=build /winpod /usr/local/bin/winpod
USER winpod
ENV WINPOD_STATE_DIR=/tmp/winpod-state
ENTRYPOINT ["/usr/local/bin/winpod", "--stdio"]
