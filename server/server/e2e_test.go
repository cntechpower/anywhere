package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cntechpower/anywhere/agent/agent"
	"github.com/cntechpower/anywhere/model"
	tlsutil "github.com/cntechpower/anywhere/tls"
)

func writePEMFile(t *testing.T, path, blockType string, der []byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := pem.Encode(f, &pem.Block{Type: blockType, Bytes: der}); err != nil {
		t.Fatal(err)
	}
}

type e2eCerts struct {
	caFile, serverCert, serverKey, clientCert, clientKey string
}

func generateE2ECerts(t *testing.T) e2eCerts {
	t.Helper()
	dir := t.TempDir()
	now := time.Now()

	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	caTpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "e2e-ca"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}

	mk := func(serial int64, cn string, dns []string, usages []x509.ExtKeyUsage) (string, string) {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		tpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: cn},
			NotBefore:    now.Add(-time.Hour),
			NotAfter:     now.Add(time.Hour),
			DNSNames:     dns,
			KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage:  usages,
		}
		der, err := x509.CreateCertificate(rand.Reader, tpl, caTpl, &key.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		certFile := filepath.Join(dir, cn+".crt")
		keyFile := filepath.Join(dir, cn+".key")
		writePEMFile(t, certFile, "CERTIFICATE", der)
		writePEMFile(t, keyFile, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key))
		return certFile, keyFile
	}

	serverCert, serverKey := mk(2, "server", []string{"anywhere.local"}, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth})
	clientCert, clientKey := mk(3, "client", nil, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth})
	caFile := filepath.Join(dir, "ca.crt")
	writePEMFile(t, caFile, "CERTIFICATE", caDER)

	return e2eCerts{caFile: caFile, serverCert: serverCert, serverKey: serverKey, clientCert: clientCert, clientKey: clientKey}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func startEchoServer(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}()
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }
}

// TestEndToEndTCPProxy exercises the whole path: agent connects over mTLS,
// registers, the server asks it for a tunnel, the agent dials the local
// service, and a client connection is proxied through.
func TestEndToEndTCPProxy(t *testing.T) {
	certs := generateE2ECerts(t)
	echoAddr, stopEcho := startEchoServer(t)
	defer stopEcho()

	mainPort := freePort(t)
	proxyPort := freePort(t)

	serverCfg, err := tlsutil.ParseServerTlsConfig(certs.serverCert, certs.serverKey, certs.caFile)
	if err != nil {
		t.Fatal(err)
	}

	s, err := New("e2e-server", mainPort, &model.UserConfig{Users: []*model.User{
		{UserName: "admin", UserPass: "admin"},
	}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.SetCredentials(serverCfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = s.Shutdown(shutdownCtx)
	}()

	a, err := agent.New("e2e-zone", "e2e-agent", "127.0.0.1", "admin", "admin", mainPort)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetCredentials(certs.clientCert, certs.clientKey, certs.caFile, "anywhere.local", false); err != nil {
		t.Fatal(err)
	}
	a.Start(ctx)
	defer a.Stop()

	deadline := time.Now().Add(5 * time.Second)
	for len(s.ListAgentInfo()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("agent did not register in time")
		}
		time.Sleep(20 * time.Millisecond)
	}

	if err := s.AddProxyConfig("admin", "e2e-zone", proxyPort, echoAddr, false, "", model.ListenTypeTCP); err != nil {
		t.Fatalf("add proxy config: %v", err)
	}

	client, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", proxyPort), 3*time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))

	payload := []byte("hello-anywhere")
	if _, err := client.Write(payload); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(client, buf); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(buf) != string(payload) {
		t.Fatalf("got %q, want %q", string(buf), string(payload))
	}

	// Close the client so the proxy handler finishes and records the counters.
	_ = client.Close()
	deadline = time.Now().Add(3 * time.Second)
	for {
		s.refreshSummary()
		if s.GetSummary().ProxyConnectTotalCount == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("proxy connect count = %d, want 1", s.GetSummary().ProxyConnectTotalCount)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestEndToEndMuxBulkHalfCloseAndBinaryUDP verifies multi-connection yamux
// multiplexing (concurrent bulk TCP transfers + TCP half-close) and the
// dedicated binary UDP data channel end-to-end over mTLS.
func TestEndToEndMuxBulkHalfCloseAndBinaryUDP(t *testing.T) {
	certs := generateE2ECerts(t)

	// Target TCP server: reads until EOF, then echoes back with a prefix.
	tcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcpLn.Close()
	go func() {
		for {
			c, err := tcpLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				data, _ := io.ReadAll(c)
				_, _ = c.Write(data)
			}(c)
		}
	}()

	// Target UDP echo server.
	udpLn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer udpLn.Close()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, err := udpLn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = udpLn.WriteToUDP(buf[:n], addr)
		}
	}()

	mainPort := freePort(t)
	tcpProxyPort := freePort(t)
	udpProxyLn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	udpProxyPort := udpProxyLn.LocalAddr().(*net.UDPAddr).Port
	_ = udpProxyLn.Close()

	serverCfg, err := tlsutil.ParseServerTlsConfig(certs.serverCert, certs.serverKey, certs.caFile)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New("e2e-mux-server", mainPort, &model.UserConfig{Users: []*model.User{
		{UserName: "admin", UserPass: "admin"},
	}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.SetCredentials(serverCfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = s.Shutdown(shutdownCtx)
	}()

	a, err := agent.New("mux-zone", "mux-agent", "127.0.0.1", "admin", "admin", mainPort)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetCredentials(certs.clientCert, certs.clientKey, certs.caFile, "anywhere.local", false); err != nil {
		t.Fatal(err)
	}
	a.SetMuxConns(2)
	a.Start(ctx)
	defer a.Stop()

	deadline := time.Now().Add(5 * time.Second)
	for len(s.ListAgentInfo()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("agent did not register in time")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Give the 2 yamux transport connections a brief moment to register.
	time.Sleep(150 * time.Millisecond)

	if err := s.AddProxyConfig("admin", "mux-zone", tcpProxyPort, tcpLn.Addr().String(), false, "", model.ListenTypeTCP); err != nil {
		t.Fatalf("add tcp proxy: %v", err)
	}
	if err := s.AddProxyConfig("admin", "mux-zone", udpProxyPort, udpLn.LocalAddr().String(), false, "", model.ListenTypeUDP); err != nil {
		t.Fatalf("add udp proxy: %v", err)
	}

	// 1. Concurrent TCP bulk + half-close test (8 streams x 256KiB = 2MiB).
	payload := bytes.Repeat([]byte("0123456789abcdef"), 16*1024) // 256 KiB
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", tcpProxyPort), 3*time.Second)
			if err != nil {
				errCh <- fmt.Errorf("stream %d dial: %w", idx, err)
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			if _, err := c.Write(payload); err != nil {
				errCh <- fmt.Errorf("stream %d write: %w", idx, err)
				return
			}
			if err := c.(*net.TCPConn).CloseWrite(); err != nil {
				errCh <- fmt.Errorf("stream %d closeWrite: %w", idx, err)
				return
			}
			got, err := io.ReadAll(c)
			if err != nil {
				errCh <- fmt.Errorf("stream %d read: %w", idx, err)
				return
			}
			if !bytes.Equal(got, payload) {
				errCh <- fmt.Errorf("stream %d payload mismatch: got %d bytes, want %d", idx, len(got), len(payload))
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	// 2. Binary UDP round-trip test (20 MTU-sized datagrams).
	udpClient, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: udpProxyPort})
	if err != nil {
		t.Fatal(err)
	}
	defer udpClient.Close()
	_ = udpClient.SetDeadline(time.Now().Add(5 * time.Second))

	udpPayload := bytes.Repeat([]byte("U"), 1400)
	recvBuf := make([]byte, 2048)
	for i := 0; i < 20; i++ {
		udpPayload[0] = byte(i)
		if _, err := udpClient.Write(udpPayload); err != nil {
			t.Fatalf("udp write #%d: %v", i, err)
		}
		n, err := udpClient.Read(recvBuf)
		if err != nil {
			t.Fatalf("udp read #%d: %v", i, err)
		}
		if !bytes.Equal(recvBuf[:n], udpPayload) {
			t.Fatalf("udp reply #%d mismatch", i)
		}
	}
}

// TestEndToEndLegacyNoMuxFallback verifies that agents with --mux-conns=0
// continue working via the legacy token-authenticated connection pool.
func TestEndToEndLegacyNoMuxFallback(t *testing.T) {
	certs := generateE2ECerts(t)
	echoAddr, stopEcho := startEchoServer(t)
	defer stopEcho()

	mainPort := freePort(t)
	proxyPort := freePort(t)

	serverCfg, err := tlsutil.ParseServerTlsConfig(certs.serverCert, certs.serverKey, certs.caFile)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New("e2e-legacy-server", mainPort, &model.UserConfig{Users: []*model.User{
		{UserName: "admin", UserPass: "admin"},
	}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.SetCredentials(serverCfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = s.Shutdown(shutdownCtx)
	}()

	a, err := agent.New("legacy-zone", "legacy-agent", "127.0.0.1", "admin", "admin", mainPort)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetCredentials(certs.clientCert, certs.clientKey, certs.caFile, "anywhere.local", false); err != nil {
		t.Fatal(err)
	}
	a.SetMuxConns(0)
	a.Start(ctx)
	defer a.Stop()

	deadline := time.Now().Add(5 * time.Second)
	for len(s.ListAgentInfo()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("agent did not register in time")
		}
		time.Sleep(20 * time.Millisecond)
	}

	if err := s.AddProxyConfig("admin", "legacy-zone", proxyPort, echoAddr, false, "", model.ListenTypeTCP); err != nil {
		t.Fatal(err)
	}

	client, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", proxyPort), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))

	payload := []byte("legacy-fallback-ok")
	if _, err := client.Write(payload); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(client, buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, payload) {
		t.Fatalf("got %q, want %q", string(buf), string(payload))
	}
}
