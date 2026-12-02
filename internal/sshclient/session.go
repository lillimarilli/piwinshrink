package sshclient

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// ConnectOptions defines parameters for opening an interactive PTY SSH session.
type ConnectOptions struct {
	Host           string
	Port           int
	Username       string
	AuthType       string // "password" or "key"
	Password       string
	PrivateKeyPath string
	KeyPassphrase  string
	Cols           int
	Rows           int
	OnData         func(chunk string)
	OnExit         func(reason string)
}

// Session wraps a live interactive SSH client + xterm-256color PTY shell.
type Session struct {
	mu      sync.Mutex
	client  *ssh.Client
	session *ssh.Session
	stdin   io.WriteCloser
	closed  bool
}

// Connect dials a Raspberry Pi over SSH, authenticates via password or Ed25519/RSA key,
// allocates an xterm-256color pseudo-terminal, and starts an interactive shell.
func Connect(opts ConnectOptions) (*Session, error) {
	host := strings.TrimSpace(opts.Host)
	if host == "" {
		return nil, errors.New("kein SSH-Host angegeben")
	}
	port := opts.Port
	if port <= 0 {
		port = 22
	}
	user := strings.TrimSpace(opts.Username)
	if user == "" {
		user = "pi"
	}
	cols := opts.Cols
	if cols <= 0 {
		cols = 100
	}
	rows := opts.Rows
	if rows <= 0 {
		rows = 28
	}

	var authMethods []ssh.AuthMethod

	if opts.AuthType == "key" && strings.TrimSpace(opts.PrivateKeyPath) != "" {
		keyBytes, err := os.ReadFile(opts.PrivateKeyPath)
		if err != nil {
			return nil, fmt.Errorf("SSH Private-Key konnte nicht gelesen werden (%s): %w", opts.PrivateKeyPath, err)
		}
		var signer ssh.Signer
		if opts.KeyPassphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(opts.KeyPassphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(keyBytes)
		}
		if err != nil {
			return nil, fmt.Errorf("SSH Private-Key ungueltig oder passwortgeschuetzt: %w", err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	}

	if opts.Password != "" {
		pw := opts.Password
		authMethods = append(authMethods,
			ssh.Password(pw),
			// Debian / Raspberry Pi OS PAM sshd often challenges via keyboard-interactive!
			ssh.KeyboardInteractive(func(name, instruction string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = pw
				}
				return answers, nil
			}),
		)
	}

	if len(authMethods) == 0 {
		return nil, errors.New("bitte ein Passwort oder eine SSH-Key-Datei fuer die Anmeldung angeben")
	}

	clientCfg := &ssh.ClientConfig{
		User:            user,
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // Local Pi workflows re-flash SD cards & rotate host keys
		Timeout:         10 * time.Second,
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	client, err := ssh.Dial("tcp", addr, clientCfg)
	if err != nil {
		return nil, fmt.Errorf("SSH-Verbindung zu %s fehlgeschlagen: %w", addr, err)
	}

	sshSess, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("SSH-Session konnte nicht geoeffnet werden: %w", err)
	}

	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 115200,
		ssh.TTY_OP_OSPEED: 115200,
	}
	if err := sshSess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		_ = sshSess.Close()
		_ = client.Close()
		return nil, fmt.Errorf("PTY-Anforderung fehlgeschlagen: %w", err)
	}

	stdinPipe, err := sshSess.StdinPipe()
	if err != nil {
		_ = sshSess.Close()
		_ = client.Close()
		return nil, err
	}
	stdoutPipe, err := sshSess.StdoutPipe()
	if err != nil {
		_ = sshSess.Close()
		_ = client.Close()
		return nil, err
	}
	stderrPipe, err := sshSess.StderrPipe()
	if err != nil {
		_ = sshSess.Close()
		_ = client.Close()
		return nil, err
	}

	if err := sshSess.Shell(); err != nil {
		_ = sshSess.Close()
		_ = client.Close()
		return nil, fmt.Errorf("Interaktive Shell konnte nicht gestartet werden: %w", err)
	}

	s := &Session{
		client:  client,
		session: sshSess,
		stdin:   stdinPipe,
	}

	pump := func(r io.Reader) {
		buf := make([]byte, 4096)
		for {
			n, rErr := r.Read(buf)
			if n > 0 && opts.OnData != nil {
				opts.OnData(string(buf[:n]))
			}
			if rErr != nil {
				break
			}
		}
	}
	go pump(stdoutPipe)
	go pump(stderrPipe)

	go func() {
		waitErr := sshSess.Wait()
		s.mu.Lock()
		alreadyClosed := s.closed
		s.closed = true
		s.mu.Unlock()
		_ = client.Close()
		if !alreadyClosed && opts.OnExit != nil {
			if waitErr != nil {
				opts.OnExit(fmt.Sprintf("Verbindung beendet (%v)", waitErr))
			} else {
				opts.OnExit("Abgemeldet (Session beendet).")
			}
		}
	}()

	return s, nil
}

// Write sends raw terminal keystrokes (including ANSI sequences, arrows, Ctrl+C, Enter) to the remote PTY.
func (s *Session) Write(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.stdin == nil {
		return errors.New("SSH-Session ist nicht verbunden")
	}
	_, err := s.stdin.Write(data)
	return err
}

// Resize informs the remote PTY about updated terminal dimensions (cols x rows).
func (s *Session) Resize(cols, rows int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.session == nil || cols <= 0 || rows <= 0 {
		return nil
	}
	return s.session.WindowChange(rows, cols)
}

// Close terminates the SSH session and underlying TCP connection cleanly.
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	stdin := s.stdin
	sess := s.session
	cli := s.client
	s.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if sess != nil {
		_ = sess.Close()
	}
	if cli != nil {
		return cli.Close()
	}
	return nil
}
