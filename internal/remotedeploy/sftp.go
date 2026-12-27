package remotedeploy

import (
	"errors"
	"io"
	"net"
	"strconv"
	"time"

	"github.com/Rethunk-Tech/go-safefs"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type sftpRemote struct {
	ssh *ssh.Client
	c   *sftp.Client
}

// dialSFTP trusts one host key: the pinned fingerprint. Any other key (or none pinned yet) fails with an
// UntrustedError carrying what the host showed.
func dialSFTP(cfg Config) (remote, error) { //nolint:ireturn // both protocols return the same interface
	var seen *UntrustedError
	conf := &ssh.ClientConfig{
		User: cfg.Username,
		Auth: []ssh.AuthMethod{ssh.Password(cfg.Password)},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			fp := ssh.FingerprintSHA256(key)
			if cfg.Pin != "" && fp == cfg.Pin {
				return nil
			}
			seen = &UntrustedError{Fingerprint: fp, Changed: cfg.Pin != ""}
			return seen
		},
		Timeout: 20 * time.Second,
	}
	conn, err := ssh.Dial("tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), conf)
	if err != nil {
		if seen != nil {
			return nil, seen
		}
		return nil, err
	}
	c, err := sftp.NewClient(conn)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &sftpRemote{ssh: conn, c: c}, nil
}

func (r *sftpRemote) read(path string) ([]byte, error) {
	f, err := r.c.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return safefs.ReadCapped(f, maxManifest)
}

func (r *sftpRemote) write(path string, src io.Reader) error {
	f, err := r.c.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, src); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (r *sftpRemote) rename(from, to string) error {
	if err := r.c.PosixRename(from, to); err == nil {
		return nil
	}
	if err := r.c.Remove(to); err != nil && !isNotExist(err) {
		return err
	}
	return r.c.Rename(from, to)
}

func (r *sftpRemote) remove(path string) error { return r.c.Remove(path) }

func (r *sftpRemote) mkdirAll(path string) error { return r.c.MkdirAll(path) }

func (r *sftpRemote) close() error { return errors.Join(r.c.Close(), r.ssh.Close()) }
