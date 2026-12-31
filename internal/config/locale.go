package config

import (
	"os"
	"strings"
)

// CLIText follows the terminal, independent of any connected UI's preferences.
// Do not use it for JSON, machine-readable identifiers or shared reports.
func CLIText(zh, en string) string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		value := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
		if value == "" {
			continue
		}
		if i := strings.IndexAny(value, "_-.@"); i != -1 {
			value = value[:i]
		}
		if value == "zh" {
			return zh
		}
		break
	}
	return en
}
