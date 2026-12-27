FROM golang:1.26-alpine AS builder
WORKDIR /app
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o parthasarathi ./cmd/parthasarathi

FROM alpine:3.19
WORKDIR /app
RUN apk add --no-cache ca-certificates
COPY --from=builder /app/parthasarathi /app/parthasarathi
EXPOSE 8080
ENTRYPOINT ["/app/parthasarathi"]
