package hosttest

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Server is a real sshd for this user, on a loopback port, behind a proxy that
// can lose the connection. It uses nothing from the user's own SSH setup.
type Server struct {
	Config string // of the ssh client; the host is called box
	dir    string
	proxy  net.Listener

	mu     sync.Mutex
	conns  []net.Conn
	frozen bool
	count  int
}

// Serve starts sshd for h with the given login shell.
func (h Host) Serve(t *testing.T, shell string) *Server {
	t.Helper()
	sshd := "/usr/sbin/sshd"
	if _, err := os.Stat(sshd); err != nil {
		if os.Getenv("ASB_REQUIRE_SSHD") != "" {
			t.Fatal(err)
		}
		t.Skip("no sshd")
	}
	shell, err := exec.LookPath(shell)
	if err != nil {
		if os.Getenv("ASB_REQUIRE_SHELLS") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "sshd") // t.TempDir can be too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	s := &Server{dir: dir}
	s.Config = filepath.Join(s.dir, "ssh_config")
	s.NewHostKey(t)
	keygen(t, filepath.Join(s.dir, "key"))
	backend := listen(t)
	addr := backend.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	_ = backend.Close()
	files := map[string]string{
		// Everything a real login has, except that it uses the test's home and shell.
		"login": fmt.Sprintf("#!/bin/sh\nexport HOME='%s/home' SHELL='%s' PATH=/usr/bin:/bin\ncd\nexec \"$SHELL\" -c \"$SSH_ORIGINAL_COMMAND\"\n", h.Dir, shell),
		"sshd_config": fmt.Sprintf(`ListenAddress 127.0.0.1:%s
HostKey %s/host_key
AuthorizedKeysFile %s/key.pub
PidFile none
StrictModes no
UsePAM no
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitUserRC no
ForceCommand %s/login
`, port, s.dir, s.dir, s.dir),
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(s.dir, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	server := exec.Command(sshd, "-D", "-e", "-f", filepath.Join(s.dir, "sshd_config"))
	log, err := os.Create(filepath.Join(s.dir, "sshd.log"))
	if err != nil {
		t.Fatal(err)
	}
	server.Stdout, server.Stderr = log, log
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = server.Process.Kill()
		_ = server.Wait()
		_ = log.Close()
		if t.Failed() {
			b, _ := os.ReadFile(log.Name())
			t.Logf("sshd:\n%s", b)
		}
	})
	s.proxy = listen(t)
	t.Cleanup(func() { _ = s.proxy.Close(); s.Drop() })
	go s.forward(addr)
	_, port, _ = net.SplitHostPort(s.proxy.Addr().String())
	// The options after the first empty line are what the app must override.
	config := fmt.Sprintf(`Host box
  HostName 127.0.0.1
  Port %s
  User "%s"
  IdentityFile %s/key
  IdentitiesOnly yes
  IdentityAgent none
  UserKnownHostsFile %s/known_hosts
  GlobalKnownHostsFile /dev/null

  ForwardAgent yes
  RemoteCommand echo hijacked
  PermitLocalCommand yes
  LocalCommand touch %s/local-command
  RequestTTY force
  ControlMaster auto
  ControlPath %s/users-own
  LocalForward %s/forwarded 127.0.0.1:1
  StrictHostKeyChecking no
`, port, me.Username, s.dir, s.dir, s.dir, s.dir, s.dir)
	if err := os.WriteFile(s.Config, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			_ = c.Close()
			return s
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("sshd does not answer")
	return nil
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func keygen(t *testing.T, path string) {
	t.Helper()
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", path).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// NewHostKey replaces the server's host key; sshd reads it when it starts.
func (s *Server) NewHostKey(t *testing.T) {
	t.Helper()
	for _, f := range []string{"host_key", "host_key.pub"} {
		_ = os.Remove(filepath.Join(s.dir, f))
	}
	keygen(t, filepath.Join(s.dir, "host_key"))
}

// Know makes the server's host key known to the client. A wrong one is what
// a client sees after the key has changed.
func (s *Server) Know(t *testing.T, wrong bool) {
	t.Helper()
	_, port, _ := net.SplitHostPort(s.proxy.Addr().String())
	file := "host_key.pub"
	if wrong {
		file = "key.pub"
	}
	key, err := os.ReadFile(filepath.Join(s.dir, file))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "known_hosts"), fmt.Appendf(nil, "[127.0.0.1]:%s %s", port, key), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Path returns a file of the server or client.
func (s *Server) Path(name string) string { return filepath.Join(s.dir, name) }

func (s *Server) forward(addr string) {
	for {
		in, err := s.proxy.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		frozen := s.frozen
		s.count++
		s.mu.Unlock()
		if frozen {
			s.keep(in)
			continue // accepts, and says nothing
		}
		out, err := net.Dial("tcp", addr)
		if err != nil {
			_ = in.Close()
			continue
		}
		s.keep(in, out)
		go func() { _, _ = io.Copy(s.gate(out), in); _ = out.Close() }()
		go func() { _, _ = io.Copy(s.gate(in), out); _ = in.Close() }()
	}
}

func (s *Server) keep(c ...net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conns = append(s.conns, c...)
}

type gate struct {
	s *Server
	w io.Writer
}

func (s *Server) gate(w io.Writer) io.Writer { return gate{s, w} }

// Write drops everything while the network is frozen.
func (g gate) Write(p []byte) (int, error) {
	g.s.mu.Lock()
	frozen := g.s.frozen
	g.s.mu.Unlock()
	if frozen {
		return len(p), nil
	}
	return g.w.Write(p)
}

// Connections returns how many there have been.
func (s *Server) Connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count
}

// Drop ends all connections.
func (s *Server) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
}

// Freeze loses all packets from now on, as a cable that was pulled.
func (s *Server) Freeze() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frozen = true
}

// Thaw ends Freeze. Lost data stays lost, so old connections are dropped.
func (s *Server) Thaw() {
	s.mu.Lock()
	s.frozen = false
	s.mu.Unlock()
	s.Drop()
}

// Stop refuses connections from now on.
func (s *Server) Stop() {
	_ = s.proxy.Close()
	s.Drop()
}
