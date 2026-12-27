package remotedeploy

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/Rethunk-Tech/go-safefs"

	"github.com/jlaffaye/ftp"
)

type ftpsRemote struct{ c *ftp.ServerConn }

// certFingerprint is the SHA-256 of a certificate as lower-case hex.
func certFingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// dialFTPS connects with explicit TLS. A certificate the system roots accept needs no pin; any other is accepted only
// when its SHA-256 equals the pinned fingerprint.
func dialFTPS(cfg Config) (remote, error) { //nolint:ireturn // both protocols return the same interface
	var seen *UntrustedError
	tlsConf := &tls.Config{
		ServerName:         cfg.Host,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // VerifyConnection below checks it, resumed sessions included
		VerifyConnection: func(cs tls.ConnectionState) error {
			raw := make([][]byte, 0, len(cs.PeerCertificates))
			for _, c := range cs.PeerCertificates {
				raw = append(raw, c.Raw)
			}
			if len(raw) == 0 {
				return errors.New("the host sent no certificate")
			}
			certs := make([]*x509.Certificate, 0, len(raw))
			for _, der := range raw {
				c, err := x509.ParseCertificate(der)
				if err != nil {
					return err
				}
				certs = append(certs, c)
			}
			inter := x509.NewCertPool()
			for _, c := range certs[1:] {
				inter.AddCert(c)
			}
			if _, err := certs[0].Verify(x509.VerifyOptions{DNSName: cfg.Host, Intermediates: inter}); err == nil {
				return nil
			}
			fp := certFingerprint(raw[0])
			if cfg.Pin != "" && fp == cfg.Pin {
				return nil
			}
			seen = &UntrustedError{Fingerprint: fp, Changed: cfg.Pin != ""}
			return seen
		},
	}
	c, err := ftp.Dial(net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		ftp.DialWithTimeout(20*time.Second), ftp.DialWithExplicitTLS(tlsConf))
	if err != nil {
		if seen != nil {
			return nil, seen
		}
		return nil, err
	}
	if err := c.Login(cfg.Username, cfg.Password); err != nil {
		_ = c.Quit()
		return nil, err
	}
	return &ftpsRemote{c: c}, nil
}

// mapFTP turns a 550 reply into fs.ErrNotExist.
func mapFTP(err error) error {
	var te *textproto.Error
	if errors.As(err, &te) && te.Code == 550 {
		return errors.Join(fs.ErrNotExist, err)
	}
	return err
}

func (r *ftpsRemote) read(path string) ([]byte, error) {
	resp, err := r.c.Retr(path)
	if err != nil {
		return nil, mapFTP(err)
	}
	defer func() { _ = resp.Close() }()
	return safefs.ReadCapped(resp, maxManifest)
}

func (r *ftpsRemote) write(path string, src io.Reader) error { return r.c.Stor(path, src) }

func (r *ftpsRemote) rename(from, to string) error {
	if err := r.c.Rename(from, to); err == nil {
		return nil
	}
	if err := r.c.Delete(to); err != nil && !isNotExist(mapFTP(err)) {
		return err
	}
	return r.c.Rename(from, to)
}

func (r *ftpsRemote) remove(path string) error { return mapFTP(r.c.Delete(path)) }

func (r *ftpsRemote) mkdirAll(path string) error {
	cur := ""
	if strings.HasPrefix(path, "/") {
		cur = "/"
	}
	for seg := range strings.SplitSeq(strings.Trim(path, "/"), "/") {
		if seg == "" {
			continue
		}
		cur = strings.TrimRight(cur, "/") + "/" + seg
		if !strings.HasPrefix(path, "/") {
			cur = strings.TrimPrefix(cur, "/")
		}
		// An existing folder answers 550; a real failure shows when the file inside is written.
		_ = r.c.MakeDir(cur)
	}
	return nil
}

func (r *ftpsRemote) close() error { return r.c.Quit() }
