package ledgerclient

import (
	"context"
	"crypto/ed25519"
	"errors"
	"testing"

	pb "gateway/gen/ledger/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

type keyAuth struct {
	pb.AuthClient
	reply *pb.Key
	err   error
}

func (a keyAuth) VerificationKey(ctx context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*pb.Key, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return a.reply, a.err
}
func TestVerificationKey(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply *pb.Key
		err   error
		valid bool
	}{
		{"valid", &pb.Key{PublicKey: make([]byte, ed25519.PublicKeySize)}, nil, true},
		{"empty", nil, nil, false}, {"short", &pb.Key{PublicKey: []byte{1}}, nil, false},
		{"RPC error", nil, errors.New("unavailable"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Client{Auth: keyAuth{reply: tc.reply, err: tc.err}}
			key, err := c.VerificationKey(context.Background())
			if (err == nil) != tc.valid || (tc.valid && len(key) != ed25519.PublicKeySize) {
				t.Fatalf("key len=%d error=%v", len(key), err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := Client{Auth: keyAuth{}}
	if _, err := c.VerificationKey(ctx); err == nil {
		t.Fatal("canceled key request succeeded")
	}
}
