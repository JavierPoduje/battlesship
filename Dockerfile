# syntax=docker/dockerfile:1.7
# Three stages: build the web client, build the Go binary that embeds it,
# ship only the binary on a distroless base (no shell, no package manager).

FROM node:24-alpine AS web
WORKDIR /src
RUN corepack enable
COPY design ./design
COPY web/package.json web/pnpm-lock.yaml ./web/
RUN cd web && pnpm install --frozen-lockfile
COPY web ./web
RUN cd web && pnpm build

FROM golang:1.27-alpine AS go
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=dev
RUN go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/battlesship ./cmd/battlesship

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=go /out/battlesship /battlesship
ENV HTTP_ADDR=:8080 SSH_ADDR=:2222 LOG_FORMAT=json
EXPOSE 8080 2222
USER nonroot:nonroot
ENTRYPOINT ["/battlesship"]
