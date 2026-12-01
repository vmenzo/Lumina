FROM golang:1.27-alpine AS builder
WORKDIR /src
RUN apk add --no-cache ca-certificates tzdata
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/lumina-api ./cmd/server && \
    CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/lumina-worker ./cmd/worker

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata ttf-dejavu font-wqy-zenhei
WORKDIR /app
COPY --from=builder /out/lumina-api /app/lumina-api
COPY --from=builder /out/lumina-worker /app/lumina-worker
RUN mkdir -p /data/uploads
EXPOSE 8080
CMD ["/app/lumina-api"]
