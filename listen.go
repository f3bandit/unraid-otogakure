// Otogakure: one port for both https and plain http. The certificate is Unraid's own (for its myunraid.net name),
// which no address typed as an IP can match, so plain http to the port, and https reached by IP, are sent on to
// the name the certificate is for.
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"
)

// certHost: the name the certificate is for, for this server ("*.x.myunraid.net" -> "200-200-200-54.x.myunraid.net").
func certHost(c Config) string {
	cert, err := loadCert(c.CertFile)
	if err != nil || cert.Leaf == nil {
		return ""
	}
	for _, n := range cert.Leaf.DNSNames {
		if strings.HasPrefix(n, "*.") {
			return strings.ReplaceAll(c.ShareHost, ".", "-") + n[1:]
		}
	}
	if len(cert.Leaf.DNSNames) > 0 {
		return cert.Leaf.DNSNames[0]
	}
	return ""
}

// toCertName sends requests that came by IP (or plain http) to https://<certificate name>:<port>/...
func toCertName(next http.Handler, plain bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := getCfg()
		host, _, _ := strings.Cut(r.Host, ":")
		local := strings.HasPrefix(r.RemoteAddr, "127.0.0.1:")
		byIP := net.ParseIP(host) != nil && !strings.HasPrefix(r.URL.Path, "/api/")
		if name := certHost(c); name != "" && !local && (plain || byIP) {
			http.Redirect(w, r, "https://"+name+":"+c.Port+r.URL.RequestURI(), http.StatusFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// chanListener hands out the connections the splitter sorted to it.
type chanListener struct {
	addr  net.Addr
	conns chan net.Conn
	done  chan struct{}
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, errors.New("closed")
	}
}
func (l *chanListener) Close() error   { return nil }
func (l *chanListener) Addr() net.Addr { return l.addr }

// peekConn keeps the byte read to tell https from http.
type peekConn struct {
	net.Conn
	r *bufio.Reader
}

func (p *peekConn) Read(b []byte) (int, error) { return p.r.Read(b) }

// serveSplit serves https and plain http on one port: a TLS handshake starts with 0x16.
func serveSplit(addr string, tlsSrv, plainSrv *http.Server) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	tl := &chanListener{ln.Addr(), make(chan net.Conn), done}
	pl := &chanListener{ln.Addr(), make(chan net.Conn), done}
	go tlsSrv.ServeTLS(tl, "", "")
	go plainSrv.Serve(pl)
	for {
		conn, err := ln.Accept()
		if err != nil {
			close(done)
			return err
		}
		go func() {
			conn.SetReadDeadline(time.Now().Add(10 * time.Second))
			br := bufio.NewReader(conn)
			first, err := br.Peek(1)
			conn.SetReadDeadline(time.Time{})
			if err != nil {
				conn.Close()
				return
			}
			pc := &peekConn{conn, br}
			if first[0] == 0x16 {
				tl.conns <- pc
			} else {
				pl.conns <- pc
			}
		}()
	}
}
