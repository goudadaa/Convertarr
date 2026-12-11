package discovery

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestDetectLANIP(t *testing.T) {
	ip := DetectLANIP()
	if net.ParseIP(ip) == nil {
		t.Fatalf("expected valid IP, got %q", ip)
	}
}

func TestServeResponderAndDiscover(t *testing.T) {
	// Reserve an ephemeral UDP port, then release it for ServeResponder.
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := pc.LocalAddr().(*net.UDPAddr).Port
	_ = pc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- ServeResponder(ctx, port, 18090)
	}()

	time.Sleep(50 * time.Millisecond)

	found, err := DiscoverController(ctx, port, 3*time.Second)
	if err != nil {
		t.Fatalf("DiscoverController failed: %v", err)
	}
	if !strings.HasPrefix(found, "http://") || !strings.HasSuffix(found, ":18090") {
		t.Fatalf("unexpected discovered URL: %q", found)
	}
}
