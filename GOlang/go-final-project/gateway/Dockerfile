FROM golang:1.24.11-alpine3.22 AS build
WORKDIR /src
ENV GOTOOLCHAIN=local
COPY gateway/go.mod gateway/go.sum ./
RUN go mod download
COPY gateway/ ./
RUN CGO_ENABLED=0 go build -buildvcs=false -mod=readonly -trimpath -ldflags "-s -w" -o /out/gateway .

FROM alpine:3.22.2
WORKDIR /app
RUN apk add --no-cache ca-certificates wget
COPY --from=build /out/gateway /app/gateway
USER 65534:65534
EXPOSE 8080
CMD ["/app/gateway"]
