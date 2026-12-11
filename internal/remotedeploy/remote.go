package remotedeploy

import (
	"errors"
	"io"
	"io/fs"
	"strings"
)

// Protocols a host can be reached by.
const (
	SFTP = "sftp"
	FTPS = "ftps"
)

// Config says where and how to reach a host. Pin is the fingerprint the user accepted, empty before the first accept.
type Config struct {
	Host     string
	Port     int
	Protocol string
	Username string
	Password string
	Path     string
	Pin      string
}

// UntrustedError means the host's key or certificate is not the pinned one. Fingerprint is what the host showed;
// Changed is true when a different one was pinned before.
type UntrustedError struct {
	Fingerprint string
	Changed     bool
}

func (e *UntrustedError) Error() string {
	if e.Changed {
		return "the host's key changed since you trusted it"
	}
	return "the host is not trusted yet"
}

// remote is the part of a connection a deploy uses; paths are slash-separated.
type remote interface {
	read(path string) ([]byte, error) // fs.ErrNotExist when absent
	write(path string, r io.Reader) error
	rename(from, to string) error // replaces to
	remove(path string) error     // fs.ErrNotExist when absent
	mkdirAll(path string) error
	close() error
}

func dial(cfg Config) (remote, error) { //nolint:ireturn // both protocols return the same interface
	switch cfg.Protocol {
	case SFTP:
		return dialSFTP(cfg)
	case FTPS:
		return dialFTPS(cfg)
	}
	return nil, errors.New("the protocol must be sftp or ftps")
}

func joinRemote(base, rel string) string {
	return strings.TrimRight(base, "/") + "/" + rel
}

func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }
