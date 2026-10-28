package runtime

import (
	"crypto/sha256"
	"encoding/hex"
)

// dockerVolumeName is the deterministic Docker volume name for one declared
// volume of one deployment: `mcp-<id>-<volume>-<8 hex of sha256(volume)>`.
//
// Joining the id and the volume key with the same separator both of them may
// contain is not injective on its own: manifest ids may hold `-` and so may
// volume keys, so ("shop", "db-data") and ("shop-db", "data") would both compose
// `mcp-shop-db-data` and share one volume — deleting either instance with
// `?purgeStorage=true` would then destroy the other's data. The trailing digest
// makes the composition injective: equal names imply equal trailing 8 hex,
// which (barring a sha256 collision) implies an equal volume key, which implies
// an equal id.
//
// The purge in docker_observation.go must use this same helper: composing the
// name a second time by hand is exactly how the two paths drift apart.
func VolumeName(id, volumeName string) string {
	digest := sha256.Sum256([]byte(volumeName))
	return "mcp-" + id + "-" + volumeName + "-" + hex.EncodeToString(digest[:4])
}
