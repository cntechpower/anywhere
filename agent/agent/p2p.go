package agent

import (
	"context"
	"encoding/base64"
	"net"
	"time"

	"github.com/cntechpower/anywhere/conn"
	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/model"
	"github.com/cntechpower/anywhere/pkg/p2p"
	"github.com/cntechpower/anywhere/util"
)

const p2pHandshakeTimeout = 5 * time.Second

func (a *Agent) handleP2PPunchReq(msg *model.P2PPunchReqMsg) {
	h := log.NewHeader("agentP2P").With("zone", a.zone, "agent_id", a.id, "local_addr", msg.LocalAddr, "port", msg.RemotePort)

	key, err := base64.StdEncoding.DecodeString(msg.SessionKey)
	if err != nil || len(key) != 32 {
		h.Warn("invalid p2p session key", "error", err)
		return
	}
	rvAddr, err := net.ResolveUDPAddr("udp", msg.RendezvousAddr)
	if err != nil {
		h.Warn("resolve rendezvous addr failed", "rendezvous", msg.RendezvousAddr, "error", err)
		return
	}
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{Port: 0})
	if err != nil {
		h.Warn("listen udp for p2p failed", "error", err)
		return
	}

	ctx, cancel := context.WithTimeout(a.ctx, 2*p2pHandshakeTimeout)
	defer cancel()

	peerAddr, err := p2p.RequestPair(ctx, udpConn, rvAddr, p2p.RoleAgent, msg.Token, p2pHandshakeTimeout)
	if err != nil {
		_ = udpConn.Close()
		h.Warn("p2p rendezvous pairing failed", "error", err)
		return
	}
	confirmed, err := p2p.HolePunch(ctx, udpConn, peerAddr, msg.Token, p2pHandshakeTimeout)
	if err != nil {
		_ = udpConn.Close()
		h.Warn("p2p hole punch failed (visitor will fall back to relay)", "peer_addr", peerAddr.String(), "error", err)
		return
	}
	stream, err := p2p.NewSecureStream(udpConn, confirmed, key, p2p.RoleAgent)
	if err != nil {
		_ = udpConn.Close()
		h.Warn("init p2p secure stream failed", "error", err)
		return
	}
	d := net.Dialer{
		Timeout: tunnelDialTimeout,
		Control: util.SocketBufferControl(util.DefaultTCPSocketBufferSize),
	}
	dst, err := d.DialContext(a.ctx, "tcp", msg.LocalAddr)
	if err != nil {
		_ = stream.Close()
		h.Warn("dial local target for p2p failed", "error", err)
		return
	}
	h.Info("p2p direct tunnel established", "peer_addr", confirmed.String())
	idx := a.joinedConn.Add(context.Background(), conn.NewWrappedConn("p2p-visitor", stream), conn.NewWrappedConn(msg.LocalAddr, dst))
	conn.JoinConn(stream, dst)
	_ = a.joinedConn.Remove(idx)
}
