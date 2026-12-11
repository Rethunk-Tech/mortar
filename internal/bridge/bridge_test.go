package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func listen(t *testing.T) (net.Listener, int) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address is %T", ln.Addr())
	}
	return ln, addr.Port
}

// serve answers one connection per call with reply after reading the token and command lines, which it sends on got.
func serve(t *testing.T, reply string, hang bool) (port int, got chan string) {
	t.Helper()
	ln, port := listen(t)
	t.Cleanup(func() { _ = ln.Close() })
	got = make(chan string, 1)
	hold := 2 * timeout
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		r := bufio.NewReader(c)
		token, _ := r.ReadString('\n')
		cmd, _ := r.ReadString('\n')
		got <- token + cmd
		if hang {
			time.Sleep(hold)
			return
		}
		_, _ = fmt.Fprint(c, reply)
	}()
	return port, got
}

func state(port int) State { return State{Port: port, Token: "tok"} }

func TestSendOK(t *testing.T) {
	port, got := serve(t, "ok\n", false)
	if _, err := send(t.Context(), state(port), `help "a b"`); err != nil {
		t.Fatal(err)
	}
	if line := <-got; line != "tok\nhelp \"a b\"\n" {
		t.Fatalf("server saw %q", line)
	}
}

func TestSendRejected(t *testing.T) {
	port, _ := serve(t, "error: missing or oversized command\n", false)
	var re *RejectedError
	if _, err := send(t.Context(), state(port), "x"); !errors.As(err, &re) || re.Message != "missing or oversized command" {
		t.Fatalf("err = %v", err)
	}
}

func TestSendWrongToken(t *testing.T) {
	port, _ := serve(t, "error: unauthorized\n", false)
	if _, err := send(t.Context(), state(port), "x"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v", err)
	}
}

func TestSendTimeout(t *testing.T) {
	timeout = 200 * time.Millisecond
	t.Cleanup(func() { timeout = 3 * time.Second })
	port, _ := serve(t, "", true)
	start := time.Now()
	if _, err := send(t.Context(), state(port), "x"); err == nil || time.Since(start) > 2*timeout {
		t.Fatalf("err = %v after %v", err, time.Since(start))
	}
}

func TestSendWaitsAsLongAsTheCallersDeadline(t *testing.T) {
	timeout = 50 * time.Millisecond
	t.Cleanup(func() { timeout = 3 * time.Second })
	ln, port := listen(t)
	t.Cleanup(func() { _ = ln.Close() })
	pastTimeout := make(chan struct{})
	time.AfterFunc(2*timeout, func() { close(pastTimeout) })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		_, _ = bufio.NewReader(c).ReadString('\n')
		<-pastTimeout
		_, _ = fmt.Fprint(c, "ok reloaded 1\n")
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if reply, err := send(ctx, state(port), "config reload x"); err != nil || reply != "reloaded 1" {
		t.Fatalf("reply = %q, err = %v", reply, err)
	}
}

func TestSendNothingListening(t *testing.T) {
	ln, port := listen(t)
	_ = ln.Close()
	if _, err := send(t.Context(), state(port), "x"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("err = %v", err)
	}
}

func TestMultilineCommandRefusedBeforeConnecting(t *testing.T) {
	var re *RejectedError
	if _, err := send(t.Context(), state(1), "a\nb"); !errors.As(err, &re) {
		t.Fatalf("err = %v", err)
	}
}

func TestReadState(t *testing.T) {
	write := func(dir, body string) {
		if err := os.WriteFile(filepath.Join(dir, SMAPI.StateFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A Wine PID means nothing on the host, so a pid no host process has is no reason to call the game gone.
	live := `{"port":51234,"token":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","pid":2147483646}`
	cases := []struct {
		name, body string
		want       error
	}{
		{"missing", "", ErrNotReady},
		{"garbage", "{", ErrNotReady},
		{"no token", `{"port":51234,"token":""}`, ErrNotReady},
		{"injected token", `{"port":51234,"token":"abc\nFLUSHALL"}`, ErrNotReady},
		{"uppercase token", `{"port":51234,"token":"` + strings.Repeat("A", 64) + `"}`, ErrNotReady},
		{"live", live, nil},
	}
	for _, c := range cases {
		dir := t.TempDir()
		if c.body != "" {
			write(dir, c.body)
		}
		st, err := ReadState(filepath.Join(dir, SMAPI.StateFile))
		if !errors.Is(err, c.want) {
			t.Fatalf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if c.want == nil && (st.Port != 51234 || st.Token != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef") {
			t.Fatalf("%s: state = %+v", c.name, st)
		}
	}
}

func TestQueryReturnsTheRepliesJSON(t *testing.T) {
	port, got := serve(t, "ok {\"gameVersion\":\"v62\",\"plugins\":[]}\n", false)
	file := filepath.Join(t.TempDir(), BepInEx.StateFile)
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"port":%d,"token":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}`, port)
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := Query(t.Context(), file, "status")
	if err != nil || string(out) != `{"gameVersion":"v62","plugins":[]}` {
		t.Fatalf("query = %s, %v", out, err)
	}
	if line := <-got; line != "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\nstatus\n" {
		t.Fatalf("server saw %q", line)
	}
	if _, err := Query(t.Context(), file, "quit"); err == nil {
		t.Fatal("a question the companion does not answer must be refused")
	}
}

func TestQueryPerfStopSendsTheVerbAndReadsMeasured(t *testing.T) {
	port, got := serve(t, "ok {\"measured\":false}\n", false)
	file := filepath.Join(t.TempDir(), BepInEx.StateFile)
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		t.Fatal(err)
	}
	tok := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(file, []byte(fmt.Sprintf(`{"port":%d,"token":"%s"}`, port, tok)), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := Query(t.Context(), file, "perf stop")
	if err != nil || string(out) != `{"measured":false}` {
		t.Fatalf("query = %s, %v", out, err)
	}
	if line := <-got; line != tok+"\nperf stop\n" {
		t.Fatalf("server saw %q", line)
	}
}

// The overlay mods are Mortar's own too: Browse, import and share packs must not offer or copy them as a third party's.
func TestIsOwnListingMatchesTheOverlayMods(t *testing.T) {
	for name, want := range map[string]bool{
		"Mortar-StreamOverlay": true, "Mortar_StreamOverlay": true, "tech.rethunk.mortar.StreamOverlay": true,
		"Mortar-StreamOverlay-0.1.0": true,
		"StreamOverlay":              false, "Someone-StreamOverlay": false, "Mortar-OtherMod": false,
	} {
		if got := IsOwnListing(name); got != want {
			t.Errorf("IsOwnListing(%q) = %v, want %v", name, got, want)
		}
	}
}

// A status with no features is the 0.5.x companion, which served every feature there was.
func TestAStatusWithoutFeaturesReadsAsThePreSplitSet(t *testing.T) {
	var st Status
	if err := json.Unmarshal([]byte(`{"gameVersion":"1","scene":"S","plugins":[]}`), &st); err != nil {
		t.Fatal(err)
	}
	for _, f := range Features05 {
		if !st.Features.Serves(f) {
			t.Errorf("a status without features does not serve %q", f)
		}
	}
	if err := json.Unmarshal([]byte(`{"features":["console"]}`), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Features.Serves(FeatureConsole) || st.Features.Serves(FeatureOverlay) {
		t.Fatalf("features = %v", st.Features)
	}
}

func TestIsOwnListingMatchesEachSitesSpelling(t *testing.T) {
	for name, want := range map[string]bool{
		"Mortar SMAPI Bridge": true, "Mortar BepInEx Bridge": true, "MortarBepInExBridge": true,
		"Mortar-MortarBepInExBridge": true, "Rethunk-MortarBepInExBridge": true, "Mortar-MortarBepInExBridge_Valheim": true, "MortarBepInExBridge_LethalCompany": true, "MortarSmapiBridge": true,
		"Mortar": false, "BepInExPack": false, "Some-OtherBridge": false,
	} {
		if got := IsOwnListing(name); got != want {
			t.Errorf("IsOwnListing(%q) = %v", name, got)
		}
	}
}
