// Command gateway запускает HTTP API расходов, бюджетов и отчётов.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gateway/internal/api"
	"gateway/internal/ledgerclient"
)

// main запускает команду и сообщает об ошибке верхнего уровня.
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// run подключается к Ledger по gRPC, запускает HTTP-сервер и освобождает ресурсы при выходе.
func run() error {
	timeout, err := requestTimeout()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	address := os.Getenv("LEDGER_ADDR")
	if address == "" {
		address = "localhost:50051"
	}
	log.Printf("Gateway connecting to Ledger gRPC at %s", address)
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	svc, closeFn, err := ledgerclient.Dial(dialCtx, address)
	cancel()
	if err != nil {
		return fmt.Errorf("Ledger readiness check: %w", err)
	}
	log.Printf("Ledger gRPC ready at %s", address)
	defer func() {
		if err := closeFn(); err != nil {
			log.Printf("close Ledger: %v", err)
		}
	}()
	server := &http.Server{
		Addr:              ":8080",
		Handler:           api.NewHandler(svc, timeout),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
	}

	done := make(chan error, 1)
	log.Print("Gateway starting on :8080")
	go func() { done <- server.ListenAndServe() }()
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		err := <-done
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

// requestTimeout читает REQUEST_TIMEOUT до подключения к Ledger.
func requestTimeout() (time.Duration, error) {
	raw, configured := os.LookupEnv("REQUEST_TIMEOUT")
	if !configured {
		return 2 * time.Second, nil
	}
	timeout, err := time.ParseDuration(raw)
	if err != nil || timeout <= 0 {
		return 0, fmt.Errorf("REQUEST_TIMEOUT must be a positive duration such as 2s or 50ms; got %q", raw)
	}
	return timeout, nil
}
