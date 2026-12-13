package networkportal

import (
	"context"
	"net"
	"testing"
)

func TestNewForInterfaceRejectsLoopback(t *testing.T) {
	loopback, err := net.InterfaceByName("lo")
	if err != nil {
		t.Skip("loopback interface is unavailable")
	}
	if _, _, err := NewForInterface(context.Background(), loopback.Name); err == nil {
		t.Fatal("loopback interface unexpectedly accepted")
	}
}

func TestNewForInterfaceRejectsUnknownInterface(t *testing.T) {
	if _, _, err := NewForInterface(context.Background(), "seu-cli-no-such-interface"); err == nil {
		t.Fatal("unknown interface unexpectedly accepted")
	}
}
