package remotedeploy

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Rethunk-Tech/go-safefs"

	ftpserver "github.com/fclairamb/ftpserverlib"
	"github.com/pkg/sftp"
	"github.com/spf13/afero"
	"golang.org/x/crypto/ssh"
)

const testPass = "hunter2"

// startSFTP serves sftp over a loopback ssh server on the real file system.
func startSFTP(t *testing.T) Config {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	sc := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if string(p) != testPass {
			return nil, errors.New("denied")
		}
		return &ssh.Permissions{}, nil
	}}
	sc.AddHostKey(signer)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSSH(nc, sc)
		}
	}()
	return Config{Host: "127.0.0.1", Port: tcpPort(ln), Protocol: SFTP, Username: "u", Password: testPass, Path: t.TempDir()}
}

func serveSSH(nc net.Conn, sc *ssh.ServerConfig) {
	conn, chans, reqs, err := ssh.NewServerConn(nc, sc)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	go ssh.DiscardRequests(reqs)
	for nch := range chans {
		if nch.ChannelType() != "session" {
			_ = nch.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, creqs, err := nch.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range creqs {
				ok := r.Type == "subsystem" && len(r.Payload) > 4 && string(r.Payload[4:]) == "sftp"
				_ = r.Reply(ok, nil)
				if ok {
					if srv, err := sftp.NewServer(ch); err == nil {
						_ = srv.Serve()
					}
					_ = ch.Close()
				}
			}
		}()
	}
}

type ftpDriver struct {
	fs  afero.Fs
	tls *tls.Config
	ln  net.Listener
}

func (d *ftpDriver) GetSettings() (*ftpserver.Settings, error) {
	return &ftpserver.Settings{Listener: d.ln, PublicHost: "127.0.0.1"}, nil
}
func (d *ftpDriver) ClientConnected(ftpserver.ClientContext) (string, error) { return "hi", nil }
func (d *ftpDriver) ClientDisconnected(ftpserver.ClientContext)              {}
func (d *ftpDriver) GetTLSConfig() (*tls.Config, error)                      { return d.tls, nil }

//nolint:ireturn // the library's interface
func (d *ftpDriver) AuthUser(_ ftpserver.ClientContext, _, pass string) (ftpserver.ClientDriver, error) {
	if pass != testPass {
		return nil, errors.New("denied")
	}
	return d.fs, nil
}

// startFTPS serves a folder over explicit FTPS with a self-signed certificate, so no system root accepts it.
func startFTPS(t *testing.T) (Config, string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := ftpserver.NewFtpServer(&ftpDriver{
		fs:  afero.NewBasePathFs(afero.NewOsFs(), root),
		tls: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12},
		ln:  ln,
	})
	if err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	t.Cleanup(func() { _ = srv.Stop() })
	return Config{Host: "127.0.0.1", Port: tcpPort(ln), Protocol: FTPS, Username: "u", Password: testPass, Path: "/"}, root
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestDeployBothProtocols(t *testing.T) {
	sftpCfg := startSFTP(t)
	ftpCfg, ftpRoot := startFTPS(t)
	for _, c := range []struct {
		name string
		cfg  Config
		root string
	}{{"sftp", sftpCfg, sftpCfg.Path}, {"ftps", ftpCfg, ftpRoot}} {
		t.Run(c.name, func(t *testing.T) {
			cfg, root := c.cfg, c.root
			local := t.TempDir()
			put(t, filepath.Join(local, "a.txt"), "A")
			put(t, filepath.Join(local, "sub", "b.txt"), "B1")
			put(t, filepath.Join(local, "server.json"), `{"password":"x"}`)

			// First connect: nothing pinned, the host's fingerprint comes back.
			var un *UntrustedError
			if err := Test(cfg); !errors.As(err, &un) || un.Changed || un.Fingerprint == "" {
				t.Fatalf("first connect = %v", err)
			}
			wrong := cfg
			wrong.Pin = "SHA256:other"
			if err := Test(wrong); !errors.As(err, &un) || !un.Changed {
				t.Fatalf("changed key = %v", err)
			}
			cfg.Pin = un.Fingerprint
			if err := Test(cfg); err != nil {
				t.Fatal(err)
			}

			plan, err := Preview(cfg, local)
			if err != nil || len(plan.Uploads) != 2 || len(plan.Removals) != 0 {
				t.Fatalf("preview = %+v, %v", plan, err)
			}
			if exists(filepath.Join(root, "a.txt")) {
				t.Fatal("preview wrote to the host")
			}
			var done, total int
			var last string
			if _, err := Deploy(cfg, local, func(d, tot int, path string) { done, total, last = d, tot, path }); err != nil {
				t.Fatal(err)
			}
			if done != 2 || total != 2 || last == "" {
				t.Fatalf("progress ended at %d of %d (%q)", done, total, last)
			}
			if b, _ := readFile(filepath.Join(root, "sub", "b.txt")); string(b) != "B1" {
				t.Fatalf("b = %q", b)
			}
			if exists(filepath.Join(root, "server.json")) || !exists(filepath.Join(root, ManifestName)) {
				t.Fatal("server.json uploaded or manifest missing")
			}

			// A file Mortar did not upload stays when the local one goes away.
			put(t, filepath.Join(root, "keep.txt"), "theirs")
			put(t, filepath.Join(local, "sub", "b.txt"), "B2")
			_ = os.Remove(filepath.Join(local, "a.txt"))
			plan, err = Preview(cfg, local)
			if err != nil || len(plan.Uploads) != 1 || len(plan.Removals) != 1 || plan.Removals[0] != "a.txt" {
				t.Fatalf("second preview = %+v, %v", plan, err)
			}
			if _, err := Deploy(cfg, local, nil); err != nil {
				t.Fatal(err)
			}
			if exists(filepath.Join(root, "a.txt")) || !exists(filepath.Join(root, "keep.txt")) {
				t.Fatal("removed the wrong files")
			}
			if b, _ := readFile(filepath.Join(root, "sub", "b.txt")); string(b) != "B2" {
				t.Fatalf("b = %q", b)
			}

			// A manifest naming a path outside the folder is refused before anything is deleted.
			put(t, filepath.Join(root, ManifestName), `{"version":1,"files":{"../victim":{"size":1,"sha256":"x"}}}`)
			if _, err := Preview(cfg, local); err == nil {
				t.Fatal("unsafe manifest accepted")
			}
			put(t, filepath.Join(root, ManifestName), strings.Repeat(" ", maxManifest+1))
			if _, err := Preview(cfg, local); !errors.Is(err, safefs.ErrTooLarge) {
				t.Fatalf("oversized manifest = %v", err)
			}
		})
	}
}

func TestValidPath(t *testing.T) {
	for _, p := range []string{"", "/etc/passwd", "../x", "a/../b", "a//b", "a\\b", "./a", "a/", "a\x00b"} {
		if ValidPath(p) == nil {
			t.Errorf("%q accepted", p)
		}
	}
	if err := ValidPath("BepInEx/plugins/a b.dll"); err != nil {
		t.Error(err)
	}
}

func tcpPort(ln net.Listener) int {
	if a, ok := ln.Addr().(*net.TCPAddr); ok {
		return a.Port
	}
	return 0
}

func readFile(p string) ([]byte, error) { return os.ReadFile(p) }
