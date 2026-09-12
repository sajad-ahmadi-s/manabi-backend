FROM golang:1.27.1-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/api ./cmd/api

FROM alpine:3.22

RUN addgroup -S azmoon && adduser -S -G azmoon -u 10001 azmoon
COPY --from=build /out/api /usr/local/bin/azmoon-saz-api
USER azmoon
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/azmoon-saz-api"]
