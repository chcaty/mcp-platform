package sshkeys

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"

	"golang.org/x/crypto/ssh"
)

// PEM armour of an unencrypted OpenSSH private key ("openssh-key-v1").
const (
	openSSHPrivateKeyHeader = "-----BEGIN OPENSSH PRIVATE KEY-----"
	openSSHPrivateKeyFooter = "-----END OPENSSH PRIVATE KEY-----"
	openSSHKeyV1Magic       = "openssh-key-v1\x00"
)

// sshKeyUnsupportedAlgorithm is the message the TypeScript implementation
// raises for key types other than RSA and Ed25519.
const sshKeyUnsupportedAlgorithm = "Unsupported SSH public key algorithm; use RSA or Ed25519"

// SSHPublicKeyLine converts a private key (OpenSSH PEM or PKCS8 PEM) into the
// OpenSSH authorized_keys line for its public key.
//
// The returned line has no trailing newline, e.g.
// "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI...". RSA and Ed25519 keys are
// supported in the PEM formats Go understands (PKCS#1, PKCS#8 and the
// ssh-keygen "openssh-key-v1" container). Encrypted keys cannot be used to
// derive a public key and are rejected.
func SSHPublicKeyLine(privateKeyPEM string) (string, error) {
	pemText := strings.TrimSpace(privateKeyPEM)
	if pemText == "" {
		return "", errors.New("invalid SSH private key: empty PEM")
	}

	// Inside an "openssh-key-v1" container the public key is stored verbatim
	// ahead of the private section, so any algorithm it names can be reported
	// as-is. Outside of it only the key types the TypeScript implementation
	// understands are accepted.
	openSSHFormat := strings.HasPrefix(pemText, openSSHPrivateKeyHeader)
	if openSSHFormat {
		if err := sshKeyValidateOpenSSHContainer(pemText); err != nil {
			return "", err
		}
	}

	signer, err := sshKeySignerFromPEM([]byte(pemText))
	if err != nil {
		return "", err
	}
	publicKey := signer.PublicKey()
	if !openSSHFormat && publicKey.Type() != ssh.KeyAlgoED25519 && publicKey.Type() != ssh.KeyAlgoRSA {
		return "", errors.New(sshKeyUnsupportedAlgorithm)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(publicKey))), nil
}

// sshKeySignerFromPEM parses a PEM private key and wraps it in an SSH signer so
// its public key can be derived. Encrypted keys are reported with a stable
// message instead of the parser's passphrase error.
func sshKeySignerFromPEM(pemBytes []byte) (ssh.Signer, error) {
	raw, err := ssh.ParseRawPrivateKey(pemBytes)
	if err != nil {
		var passphraseMissing *ssh.PassphraseMissingError
		if errors.As(err, &passphraseMissing) {
			return nil, errors.New("Encrypted SSH private keys cannot be used to derive a public key")
		}
		return nil, err
	}
	return ssh.NewSignerFromKey(raw)
}

// sshKeyValidateOpenSSHContainer checks the header of an "openssh-key-v1"
// container the way the TypeScript implementation does, so a corrupt or
// passphrase-protected key yields the same user-visible error before the
// parser runs.
func sshKeyValidateOpenSSHContainer(pemText string) error {
	body := pemText
	if index := strings.Index(body, openSSHPrivateKeyHeader); index >= 0 {
		body = body[index+len(openSSHPrivateKeyHeader):]
	}
	if index := strings.Index(body, openSSHPrivateKeyFooter); index >= 0 {
		body = body[:index]
	}
	body = strings.Join(strings.Fields(body), "")
	if body == "" {
		return errors.New("Empty OpenSSH private key")
	}

	container, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return errors.New("Invalid OpenSSH private key container")
	}
	if len(container) < len(openSSHKeyV1Magic) || string(container[:len(openSSHKeyV1Magic)]) != openSSHKeyV1Magic {
		return errors.New("Invalid OpenSSH private key container")
	}

	cursor := len(openSSHKeyV1Magic)
	cipherName, cursor, err := sshKeyReadString(container, cursor)
	if err != nil {
		return err
	}
	// kdfname, then kdfoptions.
	if _, cursor, err = sshKeyReadString(container, cursor); err != nil {
		return err
	}
	if _, cursor, err = sshKeyReadString(container, cursor); err != nil {
		return err
	}
	if cursor+4 > len(container) {
		return errors.New("Invalid OpenSSH private key container")
	}
	if count := binary.BigEndian.Uint32(container[cursor:]); count < 1 {
		return errors.New("Invalid OpenSSH private key: no keys")
	}
	if cipherName != "none" {
		return errors.New("Encrypted OpenSSH private keys cannot be used to derive a public key")
	}
	return nil
}

// sshKeyReadString reads one length-prefixed SSH string at offset.
func sshKeyReadString(buf []byte, offset int) (string, int, error) {
	if offset < 0 || offset+4 > len(buf) {
		return "", 0, errors.New("Invalid OpenSSH private key container")
	}
	length := int(binary.BigEndian.Uint32(buf[offset:]))
	start := offset + 4
	if length < 0 || start+length > len(buf) {
		return "", 0, errors.New("Invalid OpenSSH private key container")
	}
	return string(buf[start : start+length]), start + length, nil
}
