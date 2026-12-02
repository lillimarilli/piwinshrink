package sshclient

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
)

// GeneratedKeyPair describes a newly generated Ed25519 SSH key pair saved in ./ssh_keys/.
type GeneratedKeyPair struct {
	Name               string `json:"name"`
	PrivateKeyRelPath  string `json:"privateKeyRelPath"`
	PrivateKeyFullPath string `json:"privateKeyFullPath"`
	PublicKeyFullPath  string `json:"publicKeyFullPath"`
	PublicKeyLine      string `json:"publicKeyLine"`
}

var nonSafeKeyChars = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// GenerateEd25519KeyPair creates a fresh OpenSSH Ed25519 private/public key pair inside `<baseDir>/ssh_keys/`.
func GenerateEd25519KeyPair(baseDir, label, comment string) (*GeneratedKeyPair, error) {
	if strings.TrimSpace(baseDir) == "" {
		baseDir = LaunchDir()
	}
	safeLabel := nonSafeKeyChars.ReplaceAllString(strings.TrimSpace(label), "_")
	safeLabel = strings.Trim(safeLabel, "_")
	if safeLabel == "" {
		safeLabel = "piwinshrink"
	}
	if strings.TrimSpace(comment) == "" {
		comment = safeLabel + "@piwinshrink"
	}

	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("Ed25519 Schluesselgenerierung fehlgeschlagen: %w", err)
	}

	pemBlock, err := ssh.MarshalPrivateKey(privKey, comment)
	if err != nil {
		return nil, fmt.Errorf("OpenSSH Private-Key Kodierung fehlgeschlagen: %w", err)
	}
	privPEM := pem.EncodeToMemory(pemBlock)

	sshPub, err := ssh.NewPublicKey(pubKey)
	if err != nil {
		return nil, err
	}
	pubLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))) + " " + comment

	keysDir := filepath.Join(baseDir, "ssh_keys")
	if err := os.MkdirAll(keysDir, 0o700); err != nil {
		return nil, err
	}

	baseFile := safeLabel + "_ed25519"
	privFull := filepath.Join(keysDir, baseFile)
	// Avoid silently overwriting an existing private key by appending a counter if needed
	for idx := 2; idx < 100; idx++ {
		if _, sErr := os.Stat(privFull); os.IsNotExist(sErr) {
			break
		}
		baseFile = fmt.Sprintf("%s_%d_ed25519", safeLabel, idx)
		privFull = filepath.Join(keysDir, baseFile)
	}
	pubFull := privFull + ".pub"

	if err := os.WriteFile(privFull, privPEM, 0o600); err != nil {
		return nil, fmt.Errorf("konnte Private-Key nicht speichern: %w", err)
	}
	if err := os.WriteFile(pubFull, []byte(pubLine+"\n"), 0o644); err != nil {
		return nil, fmt.Errorf("konnte Public-Key nicht speichern: %w", err)
	}

	relPriv := filepath.Join("ssh_keys", baseFile)

	return &GeneratedKeyPair{
		Name:               baseFile,
		PrivateKeyRelPath:  relPriv,
		PrivateKeyFullPath: privFull,
		PublicKeyFullPath:  pubFull,
		PublicKeyLine:      pubLine,
	}, nil
}
