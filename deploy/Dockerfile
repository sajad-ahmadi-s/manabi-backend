FROM golang:1.27.5-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/api ./cmd/api
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/admin ./cmd/admin

FROM alpine:3.22

RUN apk --no-cache upgrade

RUN addgroup -S azmoon && adduser -S -G azmoon -u 10001 azmoon
RUN mkdir -p /var/lib/azmoon-saz/files \
    && chown -R azmoon:azmoon /var/lib/azmoon-saz
COPY --from=build /out/api /usr/local/bin/azmoon-saz-api
COPY --from=build /out/admin /usr/local/bin/azmoon-saz-admin
USER azmoon
EXPOSE 8080 8081
ENTRYPOINT ["/usr/local/bin/azmoon-saz-api"]
