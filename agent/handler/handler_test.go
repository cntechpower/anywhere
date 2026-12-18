package handler

import (
	"context"
	"testing"

	"github.com/cntechpower/anywhere/agent/agent"
	pb "github.com/cntechpower/anywhere/agent/rpc/definitions"
)

func TestAgentRPCHandler(t *testing.T) {
	a, err := agent.New("z1", "a1", "127.0.0.1", "admin", "pass", 1111)
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Start(ctx)
	defer a.Stop()

	h := &anywhereAgentRpcHandler{a: a}

	conns, err := h.ListConnections(context.Background(), &pb.Empty{})
	if err != nil {
		t.Fatalf("ListConnections: %v", err)
	}
	if len(conns.Conn) != 0 {
		t.Fatalf("expected 0 conns, got %d", len(conns.Conn))
	}

	if _, err := h.KillConnById(context.Background(), &pb.KillConnByIdInput{ConnId: 999}); err == nil {
		t.Fatal("expected error killing non-existent conn")
	}
	if _, err := h.KillAllConnections(context.Background(), &pb.Empty{}); err != nil {
		t.Fatalf("KillAllConnections: %v", err)
	}

	status, err := h.ShowStatus(context.Background(), &pb.Empty{})
	if err != nil {
		t.Fatalf("ShowStatus: %v", err)
	}
	if status.AgentId != "a1" {
		t.Fatalf("AgentId = %q, want a1", status.AgentId)
	}
}

func TestStartRpcServerRejectsNonLoopback(t *testing.T) {
	a, err := agent.New("z1", "a1", "127.0.0.1", "admin", "pass", 1111)
	if err != nil {
		t.Fatal(err)
	}
	errCh := make(chan error, 1)
	StartRpcServer(a, "0.0.0.0:1110", errCh)
	if err := <-errCh; err == nil {
		t.Fatal("expected StartRpcServer to reject non-loopback listen address")
	}
}
