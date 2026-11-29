# pgairlock with the console embedded (same origin as the API). Used by docker-compose.yml for the local demo.
FROM node:24-alpine AS web
WORKDIR /src/web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist web/dist
RUN CGO_ENABLED=0 go build -trimpath -tags webdist -o /out/pgairlock ./cmd/pgairlock

FROM alpine:3.22
RUN adduser -D -H -u 10001 pgairlock
COPY --from=build /out/pgairlock /usr/local/bin/pgairlock
USER pgairlock
ENTRYPOINT ["pgairlock"]
CMD ["serve", "--addr", "0.0.0.0:8080"]
