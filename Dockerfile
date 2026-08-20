ARG GO_BASE_IMAGE=docker.m.daocloud.io/library/golang:1.25-alpine
ARG ALPINE_BASE_IMAGE=docker.m.daocloud.io/library/alpine:3.22
ARG NGINX_BASE_IMAGE=docker.m.daocloud.io/library/nginx:1.29-alpine

FROM ${GO_BASE_IMAGE} AS api-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ontofly-api ./cmd/api

FROM ${ALPINE_BASE_IMAGE} AS api
RUN apk add --no-cache ca-certificates && addgroup -S ontofly && adduser -S -G ontofly ontofly
WORKDIR /app
COPY --from=api-build /out/ontofly-api /usr/local/bin/ontofly-api
COPY configs ./configs
COPY examples ./examples
USER ontofly
EXPOSE 8080
ENTRYPOINT ["ontofly-api"]

FROM ${NGINX_BASE_IMAGE} AS web
COPY deploy/nginx.conf /etc/nginx/conf.d/default.conf
COPY web /usr/share/nginx/html
EXPOSE 8080
