FROM golang:1.24.11-alpine3.22 AS build
WORKDIR /src/ledger
ENV GOTOOLCHAIN=local
COPY ledger/go.mod ledger/go.sum ./
RUN go mod download
COPY ledger/ ./
RUN CGO_ENABLED=0 go build -buildvcs=false -mod=readonly -trimpath -ldflags "-s -w" -o /out/ledger ./cmd/ledger

FROM alpine:3.22.2
WORKDIR /app
RUN apk add --no-cache ca-certificates
COPY --from=build /out/ledger /app/ledger
# Демонстрация ищет этот файл в текущей рабочей папке.
COPY ledger/budgets.json /app/budgets.json
USER 65534:65534
EXPOSE 50051
ENTRYPOINT ["/app/ledger"]
