package main

import (
	"os"
	"testing"
	"time"
)

// TestRequestTimeout проверяет значение по умолчанию и разбор переменной REQUEST_TIMEOUT.
func TestRequestTimeout(t *testing.T) {
	t.Setenv("REQUEST_TIMEOUT", "")
	if err := os.Unsetenv("REQUEST_TIMEOUT"); err != nil {
		t.Fatal(err)
	}
	if got, err := requestTimeout(); err != nil || got != 2*time.Second {
		t.Fatalf("default timeout = %s, %v", got, err)
	}
	for _, raw := range []string{"50ms", "0s", "-1s", "bad", ""} {
		t.Run(raw, func(t *testing.T) {
			t.Setenv("REQUEST_TIMEOUT", raw)
			got, err := requestTimeout()
			if raw == "50ms" {
				if err != nil || got != 50*time.Millisecond {
					t.Fatalf("timeout = %s, %v", got, err)
				}
			} else if err == nil {
				t.Fatal("expected configuration error")
			}
		})
	}
}
