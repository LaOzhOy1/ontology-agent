ARG GO_BASE_IMAGE=docker.m.daocloud.io/library/golang:1.25-alpine
ARG ALPINE_BASE_IMAGE=docker.m.daocloud.io/library/alpine:3.22
ARG NGINX_BASE_IMAGE=docker.m.daocloud.io/library/nginx:1.29-alpine

FROM ${GO_BASE_IMAGE} AS api-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ontofly-api ./cmd/api && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ontofly-migrate ./cmd/migrate && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ontofly-migrate-agent-tenancy ./cmd/migrate-agent-tenancy && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ontofly-cleanup-runtime ./cmd/cleanup-runtime && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ontofly-delete-user-data ./cmd/delete-user-data && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ontofly-reconcile-tenancy ./cmd/reconcile-tenancy

FROM ${ALPINE_BASE_IMAGE} AS api
RUN apk add --no-cache ca-certificates && addgroup -S ontofly && adduser -S -G ontofly ontofly
WORKDIR /app
COPY --from=api-build /out/ontofly-api /usr/local/bin/ontofly-api
COPY --from=api-build /out/ontofly-migrate /usr/local/bin/ontofly-migrate
COPY --from=api-build /out/ontofly-migrate-agent-tenancy /usr/local/bin/ontofly-migrate-agent-tenancy
COPY --from=api-build /out/ontofly-cleanup-runtime /usr/local/bin/ontofly-cleanup-runtime
COPY --from=api-build /out/ontofly-delete-user-data /usr/local/bin/ontofly-delete-user-data
COPY --from=api-build /out/ontofly-reconcile-tenancy /usr/local/bin/ontofly-reconcile-tenancy
COPY configs ./configs
COPY examples ./examples
COPY migrations ./migrations
USER ontofly
EXPOSE 8080
ENTRYPOINT ["ontofly-api"]

FROM ${NGINX_BASE_IMAGE} AS web
COPY deploy/nginx.conf /etc/nginx/conf.d/default.conf
COPY web /usr/share/nginx/html
EXPOSE 8080
