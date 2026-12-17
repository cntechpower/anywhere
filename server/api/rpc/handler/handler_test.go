package handler

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/cntechpower/anywhere/dao"
	"github.com/cntechpower/anywhere/model"
	pb "github.com/cntechpower/anywhere/server/api/rpc/definitions"
	"github.com/cntechpower/anywhere/server/server"
)

func TestMain(m *testing.M) {
	_ = os.Setenv("ANYWHERE_DB_DSN", "file::memory:?cache=shared")
	dao.Init(model.GetPersistModels())
	code := m.Run()
	dao.Close()
	os.Exit(code)
}

func TestServerRPCHandlers(t *testing.T) {
	s, err := server.New("srv-test", 19111, &model.UserConfig{
		Users: []*model.User{{UserName: "admin", UserPass: "pass", IsAdmin: true}},
	}, time.Minute)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	}()

	c1, c2 := net.Pipe()
	defer func() { _ = c1.Close(); _ = c2.Close() }()
	s.RegisterAgent("admin", "z-rpc", "agent-rpc", c1)

	h := GetRpcHandlers(s)

	agents, err := h.ListAgent(context.Background(), &pb.Empty{})
	if err != nil || len(agents.Agent) != 1 || agents.Agent[0].Id != "agent-rpc" {
		t.Fatalf("ListAgent = (%+v, %v)", agents, err)
	}

	if _, err := h.AddProxyConfig(context.Background(), &pb.AddProxyConfigInput{}); err == nil {
		t.Fatal("expected error for nil config")
	}
	if _, err := h.AddProxyConfig(context.Background(), &pb.AddProxyConfigInput{
		Config: &pb.ProxyConfig{Username: "admin", ZoneName: "z-rpc", RemotePort: 0, LocalAddr: "127.0.0.1:80"},
	}); err == nil {
		t.Fatal("expected error for invalid remote port")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	if _, err := h.AddProxyConfig(context.Background(), &pb.AddProxyConfigInput{
		Config: &pb.ProxyConfig{
			Username:   "admin",
			ZoneName:   "z-rpc",
			RemotePort: int64(port),
			LocalAddr:  "127.0.0.1:8080",
		},
	}); err != nil {
		t.Fatalf("AddProxyConfig: %v", err)
	}

	list, err := h.ListProxyConfigs(context.Background(), &pb.Empty{})
	if err != nil || len(list.Config) == 0 {
		t.Fatalf("ListProxyConfigs = (%+v, %v)", list, err)
	}

	conns, err := h.ListConnections(context.Background(), &pb.ListConnsInput{ZoneName: "z-rpc"})
	if err != nil || len(conns.Conn) != 0 {
		t.Fatalf("ListConnections = (%+v, %v)", conns, err)
	}
}
