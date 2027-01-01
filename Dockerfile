FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /album ./cmd/album

FROM alpine:3.22
RUN adduser -D -H -u 10001 album
COPY --from=build /album /usr/local/bin/album
USER album
EXPOSE 8080
ENTRYPOINT ["album", "-addr", "0.0.0.0:8080"]
