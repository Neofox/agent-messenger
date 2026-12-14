FROM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY internal/ internal/
COPY cmd/dashboard/ cmd/dashboard/
COPY web/assets.go web/
COPY --from=web /src/web/dist web/dist
# Keep the SQLite compiler within a small Docker VM's memory budget.
RUN --mount=type=cache,id=relay-park-go,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOMAXPROCS=1 GOMEMLIMIT=320MiB go build -p 1 \
    -mod=readonly -trimpath -tags dashboard,relay_container -o /relay-park ./cmd/dashboard

FROM alpine:3.23
RUN mkdir -m 0700 /var/lib/relay && chown 10001:10001 /var/lib/relay
COPY --from=build /relay-park /usr/local/bin/
COPY cmd/dashboard/container.sh /usr/local/bin/
COPY LICENSE /usr/share/doc/relay-park/LICENSE
USER 10001:10001
ENTRYPOINT ["/bin/sh", "/usr/local/bin/container.sh"]
