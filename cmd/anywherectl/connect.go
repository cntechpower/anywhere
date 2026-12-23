package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/cntechpower/anywhere/conn"
	"github.com/cntechpower/anywhere/pkg/client"
	"github.com/cntechpower/anywhere/pkg/p2p"
)

func (a *cliApp) connectCmd() *cobra.Command {
	var proxyID int64
	var remotePort int
	var listenAddr string
	var timeout time.Duration
	var fallback bool

	cmd := &cobra.Command{
		Use:     "connect",
		Short:   "Listen locally and connect to a proxy rule (prefers encrypted P2P hole punching, falls back to relay)",
		Example: "  anywherectl connect --port 15900 --listen 127.0.0.1:5900",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if listenAddr == "" {
				return errUsage("--listen is required (e.g. 127.0.0.1:5900)")
			}
			c, saved, err := a.newClient()
			if err != nil {
				return err
			}
			var args []string
			if proxyID > 0 {
				args = []string{strconv.FormatInt(proxyID, 10)}
			}
			id, err := resolveProxyID(cmd.Context(), c, args, remotePort)
			if err != nil {
				return err
			}
			proxies, err := c.ListProxies(cmd.Context())
			if err != nil {
				return err
			}
			var targetRule *client.ProxyConfig
			for i := range proxies {
				if proxies[i].ID == id {
					targetRule = &proxies[i]
					break
				}
			}
			if targetRule == nil {
				return &client.APIError{StatusCode: 404, Message: fmt.Sprintf("proxy #%d not found", id)}
			}

			relayHost := ""
			if saved != nil && saved.Server != "" {
				if u, uerr := url.Parse(saved.Server); uerr == nil {
					relayHost = u.Hostname()
				}
			}
			ln, err := net.Listen("tcp", listenAddr)
			if err != nil {
				return err
			}
			defer func() { _ = ln.Close() }()
			_, _ = fmt.Fprintf(a.errOut, "listening on %s -> proxy #%d (port %d, prefer_p2p=%v, fallback=%v)\n",
				ln.Addr().String(), targetRule.ID, targetRule.RemotePort, targetRule.IsPreferP2P(), fallback)

			go func() {
				<-cmd.Context().Done()
				_ = ln.Close()
			}()

			for {
				localConn, err := ln.Accept()
				if err != nil {
					if cmd.Context().Err() != nil {
						return nil
					}
					return err
				}
				go a.handleConnectSession(cmd.Context(), c, targetRule, relayHost, localConn, timeout, fallback)
			}
		},
	}

	cmd.Flags().Int64Var(&proxyID, "id", 0, "Proxy rule ID")
	cmd.Flags().IntVarP(&remotePort, "port", "p", 0, "Resolve proxy rule ID by remote port")
	cmd.Flags().StringVarP(&listenAddr, "listen", "l", "", "Local TCP address to listen on (e.g. 127.0.0.1:5900)")
	cmd.Flags().DurationVar(&timeout, "timeout", 5*time.Second, "Timeout for P2P hole-punching attempt before fallback")
	cmd.Flags().BoolVar(&fallback, "fallback", true, "Fall back to server relay port when P2P fails or is disabled")
	return cmd
}

func (a *cliApp) handleConnectSession(
	ctx context.Context,
	c *client.Client,
	rule *client.ProxyConfig,
	relayHost string,
	localConn net.Conn,
	timeout time.Duration,
	fallback bool,
) {
	if rule.IsPreferP2P() {
		stream, peer, err := dialP2PStream(ctx, c, rule.ID, timeout)
		if err == nil {
			_, _ = fmt.Fprintf(a.errOut, "proxy #%d: p2p direct established (%s)\n", rule.ID, peer)
			conn.JoinConn(stream, localConn)
			return
		}
		_, _ = fmt.Fprintf(a.errOut, "proxy #%d: p2p failed (%v)\n", rule.ID, err)
		if !fallback {
			_ = localConn.Close()
			return
		}
	}

	if relayHost == "" {
		_, _ = fmt.Fprintf(a.errOut, "proxy #%d: relay fallback unavailable (no server host)\n", rule.ID)
		_ = localConn.Close()
		return
	}
	relayAddr := net.JoinHostPort(relayHost, strconv.FormatInt(rule.RemotePort, 10))
	d := net.Dialer{Timeout: timeout}
	remoteConn, err := d.DialContext(ctx, "tcp", relayAddr)
	if err != nil {
		_, _ = fmt.Fprintf(a.errOut, "proxy #%d: relay dial %s failed: %v\n", rule.ID, relayAddr, err)
		_ = localConn.Close()
		return
	}
	_, _ = fmt.Fprintf(a.errOut, "proxy #%d: connected via relay (%s)\n", rule.ID, relayAddr)
	conn.JoinConn(remoteConn, localConn)
}

func dialP2PStream(ctx context.Context, c *client.Client, id int64, timeout time.Duration) (*p2p.SecureStream, string, error) {
	dialResp, err := c.DialP2P(ctx, id)
	if err != nil {
		return nil, "", err
	}
	key, err := base64.StdEncoding.DecodeString(dialResp.SessionKey)
	if err != nil || len(key) != 32 {
		return nil, "", fmt.Errorf("invalid session key from server")
	}
	rvAddr, err := net.ResolveUDPAddr("udp", dialResp.RendezvousAddr)
	if err != nil {
		return nil, "", err
	}
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{Port: 0})
	if err != nil {
		return nil, "", err
	}
	pctx, cancel := context.WithTimeout(ctx, 2*timeout)
	defer cancel()

	peerAddr, err := p2p.RequestPair(pctx, udpConn, rvAddr, p2p.RoleVisitor, dialResp.Token, timeout)
	if err != nil {
		_ = udpConn.Close()
		return nil, "", err
	}
	confirmed, err := p2p.HolePunch(pctx, udpConn, peerAddr, dialResp.Token, timeout)
	if err != nil {
		_ = udpConn.Close()
		return nil, "", err
	}
	stream, err := p2p.NewSecureStream(udpConn, confirmed, key, p2p.RoleVisitor)
	if err != nil {
		_ = udpConn.Close()
		return nil, "", err
	}
	return stream, confirmed.String(), nil
}
