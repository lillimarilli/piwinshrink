package sshclient_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"piwinshrink/internal/sshclient"
)

func startMockPiSSHServer(t *testing.T, allowedPubLine string, allowedUser, allowedPass string) (host string, port int, stop func()) {
	t.Helper()

	allowedPub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(allowedPubLine))
	if err != nil {
		t.Fatalf("ParseAuthorizedKey: %v", err)
	}

	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}

	serverCfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == allowedUser && string(pass) == allowedPass {
				return nil, nil
			}
			return nil, os.ErrPermission
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, pubKey ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == allowedUser && bytes.Equal(pubKey.Marshal(), allowedPub.Marshal()) {
				return nil, nil
			}
			return nil, os.ErrPermission
		},
	}
	serverCfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(nc net.Conn) {
				defer nc.Close()
				_, chans, reqs, sErr := ssh.NewServerConn(nc, serverCfg)
				if sErr != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, chReqs, err := newChan.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range chReqs {
							switch req.Type {
							case "pty-req", "window-change":
								if req.WantReply {
									_ = req.Reply(true, nil)
								}
							case "shell":
								if req.WantReply {
									_ = req.Reply(true, nil)
								}
								_, _ = ch.Write([]byte("Welcome to Raspberry Pi OS!\r\npi@raspberrypi:~$ "))
								go func() {
									buf := make([]byte, 1024)
									for {
										n, rErr := ch.Read(buf)
										if n > 0 {
											_, _ = ch.Write([]byte("ECHO:" + string(buf[:n])))
										}
										if rErr != nil {
											return
										}
									}
								}()
							default:
								if req.WantReply {
									_ = req.Reply(false, nil)
								}
							}
						}
					}()
				}
			}(conn)
		}
	}()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", tcpAddr.Port, func() { _ = ln.Close() }
}

func TestKeygenStoreAndLivePTYSession(t *testing.T) {
	baseDir := t.TempDir()

	// 1. Test Ed25519 SSH Key Generator
	kp, err := sshclient.GenerateEd25519KeyPair(baseDir, "Wohnzimmer Pi", "pi@wohnzimmer")
	if err != nil {
		t.Fatalf("GenerateEd25519KeyPair failed: %v", err)
	}
	if !strings.HasPrefix(kp.PublicKeyLine, "ssh-ed25519 ") {
		t.Fatalf("unexpected public key format: %s", kp.PublicKeyLine)
	}
	if _, err := os.Stat(kp.PrivateKeyFullPath); err != nil {
		t.Fatalf("private key missing on disk: %v", err)
	}

	// 2. Test Portable JSON Store CRUD (piwinshrink-hosts.json in launch directory)
	store := sshclient.NewStore(baseDir)
	created, all, err := store.Upsert(sshclient.HostProfile{
		Name:           "Wohnzimmer Pi",
		Host:           "raspberrypi.local",
		Port:           22,
		Username:       "pi",
		AuthType:       "key",
		PrivateKeyPath: kp.PrivateKeyFullPath, // Must be stored as portable relative path!
	})
	if err != nil || len(all) != 1 {
		t.Fatalf("Store.Upsert create failed: %v", err)
	}
	if strings.Contains(created.PrivateKeyPath, ":") {
		t.Fatalf("expected relative PrivateKeyPath inside launch dir, got %s", created.PrivateKeyPath)
	}

	// Edit existing entry
	created.Name = "Garten Pi 5"
	_, all, err = store.Upsert(created)
	if err != nil || len(all) != 1 || all[0].Name != "Garten Pi 5" {
		t.Fatalf("Store.Upsert update failed: %v (%+v)", err, all)
	}
	if _, err := os.Stat(store.FilePath()); err != nil {
		t.Fatalf("expected %s to exist on disk", store.FilePath())
	}

	// 3. Test Live Interactive PTY SSH Session (both Key-Auth and Password-Auth!)
	host, port, stopSrv := startMockPiSSHServer(t, kp.PublicKeyLine, "pi", "raspberry123")
	defer stopSrv()

	for _, authMode := range []string{"key", "password"} {
		var mu sync.Mutex
		var received strings.Builder

		sess, err := sshclient.Connect(sshclient.ConnectOptions{
			Host:           host,
			Port:           port,
			Username:       "pi",
			AuthType:       authMode,
			Password:       "raspberry123",
			PrivateKeyPath: store.ResolveKeyPath(created.PrivateKeyPath),
			Cols:           100,
			Rows:           30,
			OnData: func(chunk string) {
				mu.Lock()
				received.WriteString(chunk)
				mu.Unlock()
			},
		})
		if err != nil {
			t.Fatalf("Connect (%s) failed: %v", authMode, err)
		}

		_ = sess.Resize(120, 40)
		if err := sess.Write([]byte("uname -a\n")); err != nil {
			t.Fatalf("Write (%s) failed: %v", authMode, err)
		}

		deadline := time.Now().Add(3 * time.Second)
		matched := false
		for time.Now().Before(deadline) {
			mu.Lock()
			txt := received.String()
			mu.Unlock()
			if strings.Contains(txt, "Welcome to Raspberry Pi OS!") && strings.Contains(txt, "ECHO:uname -a") {
				matched = true
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
		_ = sess.Close()
		if !matched {
			mu.Lock()
			got := received.String()
			mu.Unlock()
			t.Fatalf("PTY session (%s) did not receive expected output, got: %q", authMode, got)
		}
	}

	// Delete entry and confirm empty list
	afterDel, err := store.Delete(created.ID)
	if err != nil || len(afterDel) != 0 {
		t.Fatalf("Store.Delete failed: %v (%+v)", err, afterDel)
	}
}
