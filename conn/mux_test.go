package conn

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	"github.com/cntechpower/anywhere/model"
)

func TestStreamHeaderRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteTCPStreamHeader(&buf, "10.0.0.5:3306"); err != nil {
		t.Fatalf("WriteTCPStreamHeader: %v", err)
	}
	if err := WriteUDPStreamHeader(&buf); err != nil {
		t.Fatalf("WriteUDPStreamHeader: %v", err)
	}

	st, addr, err := ReadStreamHeader(&buf)
	if err != nil || st != StreamTypeTCP || addr != "10.0.0.5:3306" {
		t.Fatalf("TCP header = (%d, %q, %v)", st, addr, err)
	}
	st, addr, err = ReadStreamHeader(&buf)
	if err != nil || st != StreamTypeUDP || addr != "" {
		t.Fatalf("UDP header = (%d, %q, %v)", st, addr, err)
	}
}

func TestBinaryUDPRoundTripAndWireOverhead(t *testing.T) {
	payload := bytes.Repeat([]byte("A"), 1400)
	const addr = "127.0.0.1:51820"

	var binBuf bytes.Buffer
	if err := WriteBinaryUDP(&binBuf, 42, addr, payload); err != nil {
		t.Fatalf("WriteBinaryUDP: %v", err)
	}

	// Verify wire size efficiency vs legacy double-JSON+Base64 framing.
	legacyWire, err := json.Marshal(model.NewUDPDataMsg(42, addr, payload))
	if err != nil {
		t.Fatal(err)
	}
	if binBuf.Len() >= len(legacyWire)*2/3 {
		t.Fatalf("expected binary UDP frame (%dB) to be much smaller than legacy JSON (%dB)", binBuf.Len(), len(legacyWire))
	}

	dst := make([]byte, 2048)
	sid, gotAddr, gotData, err := ReadBinaryUDP(&binBuf, dst)
	if err != nil {
		t.Fatalf("ReadBinaryUDP: %v", err)
	}
	if sid != 42 || gotAddr != addr || !bytes.Equal(gotData, payload) {
		t.Fatalf("decoded mismatch: sid=%d addr=%q len=%d", sid, gotAddr, len(gotData))
	}
}

// TestJoinConnHalfClose verifies that a client calling CloseWrite (sending FIN)
// still receives the full response generated after EOF by the target server.
func TestJoinConnHalfClose(t *testing.T) {
	// Target echo-after-EOF server: reads until EOF, then sends reply.
	targetLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer targetLn.Close()
	go func() {
		c, err := targetLn.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		req, _ := io.ReadAll(c)
		_, _ = c.Write(append([]byte("resp:"), req...))
	}()

	// Proxy listener bridging client <-> target via JoinConn.
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()
	go func() {
		clientSide, err := proxyLn.Accept()
		if err != nil {
			return
		}
		targetSide, err := net.Dial("tcp", targetLn.Addr().String())
		if err != nil {
			_ = clientSide.Close()
			return
		}
		JoinConn(targetSide, clientSide)
	}()

	client, err := net.DialTimeout("tcp", proxyLn.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(3 * time.Second))

	if _, err := client.Write([]byte("half-close-payload")); err != nil {
		t.Fatal(err)
	}
	if err := client.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(client)
	if err != nil {
		t.Fatalf("ReadAll after CloseWrite: %v", err)
	}
	if string(got) != "resp:half-close-payload" {
		t.Fatalf("got %q, want %q", string(got), "resp:half-close-payload")
	}
}

func BenchmarkBinaryUDPEncodeDecode(b *testing.B) {
	payload := bytes.Repeat([]byte("u"), 1400)
	dst := make([]byte, 2048)
	var buf bytes.Buffer
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		if err := WriteBinaryUDP(&buf, uint32(i), "127.0.0.1:51820", payload); err != nil {
			b.Fatal(err)
		}
		if _, _, _, err := ReadBinaryUDP(&buf, dst); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLegacyJSONUDPEncodeDecode(b *testing.B) {
	payload := bytes.Repeat([]byte("u"), 1400)
	var buf bytes.Buffer
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		raw, err := json.Marshal(model.NewUDPDataMsg(uint32(i), "127.0.0.1:51820", payload))
		if err != nil {
			b.Fatal(err)
		}
		if err := writeFrame(&buf, raw); err != nil {
			b.Fatal(err)
		}
		frame, err := readFrame(&buf)
		if err != nil {
			b.Fatal(err)
		}
		var req model.RequestMsg
		if err := json.Unmarshal(frame, &req); err != nil {
			b.Fatal(err)
		}
		if _, err := model.ParseUDPDataMsg(req.Message); err != nil {
			b.Fatal(err)
		}
	}
}
