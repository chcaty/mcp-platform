package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ensureKeyFile returns the private key PEM for one row, generating and
// persisting a fresh Ed25519 pair when neither store holds one. The second
// result reports whether this call generated the pair.
//
// With a database the row is authoritative and the file is a mirror:
//
//  1. a stored key always wins and is re-materialised as a file, so a fresh
//     volume heals from the database;
//  2. otherwise an existing *file* is adopted rather than rotated — a key pair
//     already pasted into a Git host must keep matching, including one written
//     by an earlier json-backend deployment or by a peer instance;
//  3. only then is a pair generated, and the INSERT adopts the winner when a
//     concurrent instance won the row, so every mirror stays on one key pair.
func (s *SSHKeyStore) ensureKeyFile(path string, rowID string) (string, bool, error) {
	if s.db != nil {
		stored, err := s.readDatabaseKey(context.Background(), rowID)
		if err != nil {
			return "", false, err
		}
		if stored != "" {
			s.materializeKeyFile(path, stored)
			return stored, false, nil
		}
		filePEM, err := sshKeyReadPrivateKeyFile(path)
		if err != nil {
			return "", false, err
		}
		pem := filePEM
		if pem == "" {
			pem, err = sshKeyGeneratePEM()
			if err != nil {
				return "", false, err
			}
		}
		winner, err := s.storeDatabaseKey(context.Background(), rowID, pem)
		if err != nil {
			return "", false, err
		}
		if winner != pem {
			s.materializeKeyFile(path, winner)
		} else {
			s.materializeKeyFile(path, pem)
		}
		return winner, filePEM == "" && winner == pem, nil
	}

	existing, err := sshKeyReadPrivateKeyFile(path)
	if err != nil {
		return "", false, err
	}
	if existing != "" {
		return existing, false, nil
	}

	privateKey, err := sshKeyGeneratePEM()
	if err != nil {
		return "", false, err
	}
	// Exclusive creation: a peer instance sharing the volume must never have its
	// key pair silently replaced by ours.
	if err := sshKeyWriteFile(path, privateKey, true); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			return "", false, err
		}
		// Someone else owns the file now. Adopt their key pair when it holds
		// one; an empty or blank file carries no key material, so replacing it
		// cannot invalidate a public key an operator already pasted.
		winner, readErr := sshKeyReadPrivateKeyFile(path)
		if readErr != nil {
			return "", false, readErr
		}
		if winner != "" {
			return winner, false, nil
		}
		if writeErr := sshKeyWriteFile(path, privateKey, false); writeErr != nil {
			return "", false, writeErr
		}
		return privateKey, true, nil
	}
	return privateKey, true, nil
}

// readDatabaseKey reads the authoritative private key of one row.
func (s *SSHKeyStore) readDatabaseKey(ctx context.Context, rowID string) (string, error) {
	var raw []byte
	err := s.db.Pool.QueryRow(ctx,
		fmt.Sprintf("SELECT payload FROM %s WHERE id = $1 LIMIT 1", s.table), rowID).Scan(&raw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	var payload struct {
		PrivateKey string `json:"privateKey"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", fmt.Errorf("ssh deploy key row %s is not readable: %w", rowID, err)
	}
	return strings.TrimSpace(payload.PrivateKey), nil
}

// storeDatabaseKey inserts the key under rowID unless that row already exists,
// and returns the row that actually wins.
//
// `ON CONFLICT DO NOTHING ... RETURNING` yields no row on a conflict, in which
// case the existing (authoritative) row is read back rather than overwritten:
// two instances booting against an empty database must agree on one pair, since
// the loser's public key was never pasted anywhere.
func (s *SSHKeyStore) storeDatabaseKey(ctx context.Context, rowID, privateKeyPEM string) (string, error) {
	payload, err := json.Marshal(map[string]string{"privateKey": privateKeyPEM})
	if err != nil {
		return "", err
	}
	var returned []byte
	err = s.db.Pool.QueryRow(ctx,
		fmt.Sprintf(`INSERT INTO %s (id, payload) VALUES ($1, $2::jsonb)
			ON CONFLICT (id) DO NOTHING
			RETURNING payload`, s.table), rowID, payload).Scan(&returned)
	if err == nil {
		return privateKeyPEM, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	existing, readErr := s.readDatabaseKey(ctx, rowID)
	if readErr != nil {
		return "", readErr
	}
	if existing == "" {
		// The row exists but holds no usable key; the caller's pair is the only
		// one available, so it stays authoritative.
		return privateKeyPEM, nil
	}
	return existing, nil
}

// overwriteDatabaseKey replaces a row unconditionally. Only key rotation calls
// it: every other path must preserve an existing pair.
func (s *SSHKeyStore) overwriteDatabaseKey(ctx context.Context, rowID, privateKeyPEM string) error {
	payload, err := json.Marshal(map[string]string{"privateKey": privateKeyPEM})
	if err != nil {
		return err
	}
	_, err = s.db.Pool.Exec(ctx,
		fmt.Sprintf(`INSERT INTO %s (id, payload) VALUES ($1, $2::jsonb)
			ON CONFLICT (id) DO UPDATE SET payload = EXCLUDED.payload, updated_at = now()`, s.table),
		rowID, payload)
	return err
}

// materializeKeyFile writes the private key mirror, best effort.
//
// The database is the authoritative store, so an unwritable mirror (a read-only
// data directory, for instance) must not break key availability — it is recorded
// so ensurePrivateKeyPath can refuse to hand git a stale or absent file.
func (s *SSHKeyStore) materializeKeyFile(path, privateKeyPEM string) {
	if err := sshKeyWriteFile(path, privateKeyPEM, false); err != nil {
		if s.mirrorErrors == nil {
			s.mirrorErrors = make(map[string]error)
		}
		s.mirrorErrors[path] = err
		slog.Warn("could not write the SSH key mirror", "path", path, "error", err)
		return
	}
	delete(s.mirrorErrors, path)
}

// mirrorFileError must be called under s.mu. Errors are scoped to one key so
// a successful write of another mirror cannot conceal a stale identity file.
func (s *SSHKeyStore) mirrorFileError(path string) error {
	if err := s.mirrorErrors[path]; err != nil {
		return err
	}
	if !sshKeyFileExists(path) {
		return errors.New("the mirror file does not exist")
	}
	return nil
}
