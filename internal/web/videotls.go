package web

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// Encrypted streaming: MediaMTX also accepts RTSPS (8322) and RTMPS (1936),
// next to the plain ports, with the server's certificate: the public one
// (Let's Encrypt or files) when there is one, so phones trust it, otherwise
// EdgeTAK's own. EdgeTAK writes it to <data>/mediamtx-tls, which MediaMTX
// watches and reloads, and rewrites it when it changes (renewals).

type videoTLSState struct {
	mu      sync.Mutex
	rtsps   int    // port in use, 0 = off
	rtmps   int    // port in use, 0 = off
	source  string // "public" or "edgetak"
	note    string // why encryption is off, if it is
	written []byte // the certificate and key last written
}

func (s *Server) videoTLSDir() string {
	d := filepath.Join(filepath.Dir(s.PackageDir), "mediamtx-tls")
	if abs, err := filepath.Abs(d); err == nil {
		return abs
	}
	return d
}

// videoCert picks the certificate for encrypted streams.
func (s *Server) videoCert() (*tls.Certificate, string) {
	if c := s.Public.Current(); c != nil {
		return c, "public"
	}
	if s.CA != nil && len(s.CA.ServerCert.Certificate) > 0 {
		return &s.CA.ServerCert, "edgetak"
	}
	return nil, ""
}

// writeVideoCert writes the certificate and key for MediaMTX if they changed.
func (s *Server) writeVideoCert() error {
	cert, source := s.videoCert()
	if cert == nil {
		return errors.New("no certificate")
	}
	var certPEM bytes.Buffer
	for _, der := range cert.Certificate {
		pem.Encode(&certPEM, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	der, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	both := append(append([]byte{}, certPEM.Bytes()...), keyPEM...)
	t := &s.videoTLS
	t.mu.Lock()
	defer t.mu.Unlock()
	t.source = source
	if bytes.Equal(both, t.written) {
		return nil
	}
	dir := s.videoTLSDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(dir, "server.key"), keyPEM, 0o600); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(dir, "server.crt"), certPEM.Bytes(), 0o644); err != nil {
		return err
	}
	t.written = both
	return nil
}

// decideVideoTLS runs once, before MediaMTX starts: an encrypted port that
// another program holds is left off, so video still starts.
func (s *Server) decideVideoTLS() {
	vc := s.videoCfg()
	free := func(port int, name string) int {
		if port <= 0 {
			return 0
		}
		l, err := net.Listen("tcp", net.JoinHostPort(vc.BindHost, strconv.Itoa(port)))
		if err != nil {
			s.Log.Warn("encrypted video port is in use, so it stays off", "protocol", name, "port", port, "err", err)
			return 0
		}
		l.Close()
		return port
	}
	rtsps, rtmps := free(vc.RTSPSPort, "RTSPS"), free(vc.RTMPSPort, "RTMPS")
	note := ""
	if rtsps != 0 || rtmps != 0 {
		if err := s.writeVideoCert(); err != nil {
			s.Log.Warn("encrypted video is off: no certificate for it", "err", err)
			rtsps, rtmps, note = 0, 0, "no certificate: "+err.Error()
		}
	} else if vc.RTSPSPort > 0 || vc.RTMPSPort > 0 {
		note = "its ports are in use by another program"
	}
	s.videoTLS.mu.Lock()
	s.videoTLS.rtsps, s.videoTLS.rtmps, s.videoTLS.note = rtsps, rtmps, note
	s.videoTLS.mu.Unlock()
}

// keepVideoCert rewrites the certificate when it changes (a renewal).
func (s *Server) keepVideoCert(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.writeVideoCert(); err != nil {
				s.Log.Warn("can't update the certificate for encrypted video", "err", err)
			}
		}
	}
}

// videoTLSInfo is what the console shows.
func (s *Server) videoTLSInfo() (rtsps, rtmps int, source, note string) {
	t := &s.videoTLS
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rtsps, t.rtmps, t.source, t.note
}

// mediamtxTLSConfig is the encryption part of mediamtx.yml.
func (s *Server) mediamtxTLSConfig(bind func(int) string) string {
	rtsps, rtmps, _, _ := s.videoTLSInfo()
	dir := s.videoTLSDir()
	key, crt := filepath.ToSlash(filepath.Join(dir, "server.key")), filepath.ToSlash(filepath.Join(dir, "server.crt"))
	out := "# Encrypted variants (RTSPS, RTMPS) next to the plain ports.\n"
	if rtsps > 0 {
		out += "rtspEncryption: \"optional\"\nrtspsAddress: " + bind(rtsps) + "\nrtspServerKey: '" + key + "'\nrtspServerCert: '" + crt + "'\n"
	} else {
		out += "rtspEncryption: \"no\"\n"
	}
	if rtmps > 0 {
		out += "rtmpEncryption: \"optional\"\nrtmpsAddress: " + bind(rtmps) + "\nrtmpServerKey: '" + key + "'\nrtmpServerCert: '" + crt + "'\n"
	} else {
		out += "rtmpEncryption: \"no\"\n"
	}
	return out
}
