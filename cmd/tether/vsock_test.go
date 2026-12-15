package main

import (
	"errors"
	"testing"
)

func TestResolveListenTCP(t *testing.T) {
	cfg, err := resolveListen(false, 0, []string{"127.0.0.1:3333"})
	if err != nil {
		t.Fatalf("resolveListen TCP: unexpected err %v", err)
	}
	if cfg.network != "tcp" {
		t.Errorf("network = %q, want %q", cfg.network, "tcp")
	}
	if cfg.address != "127.0.0.1:3333" {
		t.Errorf("address = %q, want %q", cfg.address, "127.0.0.1:3333")
	}
	if cfg.vsockPort != 0 {
		t.Errorf("vsockPort = %d, want 0", cfg.vsockPort)
	}
}

func TestResolveListenUnix(t *testing.T) {
	cfg, err := resolveListen(true, 0, []string{"/tmp/tether.sock"})
	if err != nil {
		t.Fatalf("resolveListen unix: unexpected err %v", err)
	}
	if cfg.network != "unix" {
		t.Errorf("network = %q, want %q", cfg.network, "unix")
	}
	if cfg.address != "/tmp/tether.sock" {
		t.Errorf("address = %q, want %q", cfg.address, "/tmp/tether.sock")
	}
}

func TestResolveListenUsage(t *testing.T) {
	for name, args := range map[string][]string{
		"no-args-tcp":  nil,
		"no-args-unix": nil,
		"two-args-tcp": {"a:1", "b:2"},
	} {
		unixMode := name == "no-args-unix"
		_, err := resolveListen(unixMode, 0, args)
		if !errors.Is(err, errUsage) {
			t.Errorf("%s: err = %v, want errUsage", name, err)
		}
	}
}

func TestResolveListenVsock(t *testing.T) {
	cfg, err := resolveListen(false, 46758, nil)
	if err != nil {
		t.Fatalf("resolveListen vsock: unexpected err %v", err)
	}
	if cfg.network != "vsock" {
		t.Errorf("network = %q, want %q", cfg.network, "vsock")
	}
	if cfg.vsockPort != 46758 {
		t.Errorf("vsockPort = %d, want 46758", cfg.vsockPort)
	}
}

func TestResolveListenVsockRejectsAddressArg(t *testing.T) {
	_, err := resolveListen(false, 46758, []string{"127.0.0.1:3333"})
	if err == nil || errors.Is(err, errUsage) {
		t.Fatalf("vsock with address arg: err = %v, want hard error (not usage)", err)
	}
}

func TestResolveListenVsockUnixConflict(t *testing.T) {
	_, err := resolveListen(true, 46758, nil)
	if err == nil || errors.Is(err, errUsage) {
		t.Fatalf("unix+vsock: err = %v, want hard error (not usage)", err)
	}
}

func TestResolveListenVsockPortRange(t *testing.T) {
	if _, err := resolveListen(false, 0xffffffff, nil); err != nil {
		t.Errorf("max uint32 port: unexpected err %v", err)
	}
	if _, err := resolveListen(false, uint(0x1ffffffff), nil); err == nil {
		t.Errorf("out-of-range port: expected err, got nil")
	}
}
