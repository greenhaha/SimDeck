package scenario

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

// Marshal sorts map keys. Names, scopes and expiring credentials are not identity.
func Membership(sessions map[string]string) string {
	data, _ := json.Marshal(sessions)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
