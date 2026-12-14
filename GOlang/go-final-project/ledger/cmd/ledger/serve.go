package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"ledger"
	pb "ledger/gen/ledger/v1"
	"ledger/internal/grpcserver"
)

func ledgerPort() (string, error) {
	port := os.Getenv("LEDGER_PORT")
	if port == "" {
		port = "50051"
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("LEDGER_PORT must be an integer from 1 to 65535")
	}
	return strconv.Itoa(n), nil
}

// serveLedger инициализирует хранилище до объявления готовности gRPC.
func serveLedger(port string) error {
	if os.Getenv("JOURNAL_MODE") != "personal" {
		return fmt.Errorf("set JOURNAL_MODE=personal to enable personal journals")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	svc, issuer, closeFn, err := ledger.Open(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err := closeFn(); err != nil {
			log.Printf("close Ledger: %v", err)
		}
	}()

	host := os.Getenv("LEDGER_BIND")
	if host == "" {
		host = "127.0.0.1"
	}
	addr := net.JoinHostPort(host, port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	server := grpc.NewServer(
		grpc.MaxSendMsgSize(32<<20), grpc.MaxRecvMsgSize(32<<20),
		grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			if strings.HasPrefix(info.FullMethod, "/"+pb.LedgerService_ServiceDesc.ServiceName+"/") {
				var err error
				ctx, err = issuer.Authorize(ctx)
				if err != nil {
					return nil, err
				}
			}
			response, err := handler(ctx, req)
			if info.FullMethod != healthpb.Health_Check_FullMethodName {
				log.Printf("Ledger RPC %s: %s", info.FullMethod, status.Code(err))
			}
			return response, err
		}),
	)
	pb.RegisterAuthServer(server, issuer)
	pb.RegisterLedgerServiceServer(server, grpcserver.New(svc))
	healthService := health.NewServer()
	healthpb.RegisterHealthServer(server, healthService)
	healthService.SetServingStatus(pb.LedgerService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)

	done := make(chan error, 1)
	log.Printf("Ledger gRPC listening on %s", addr)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		healthService.Shutdown()
		graceful := make(chan struct{})
		go func() {
			server.GracefulStop()
			close(graceful)
		}()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-graceful:
		case <-timer.C:
			server.Stop()
			<-graceful
		}
		return <-done
	}
}

func checkLedger(port string) error {
	conn, err := grpc.NewClient(net.JoinHostPort("127.0.0.1", port), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{Service: pb.LedgerService_ServiceDesc.ServiceName})
	if err != nil {
		return err
	}
	if res.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		return fmt.Errorf("Ledger readiness: %s", res.GetStatus())
	}
	return nil
}
