//go:build !windows

package lang

import "os"

// systemLanguage vrátí jazyk hlášení, např. cs_CZ.UTF-8.
func systemLanguage() string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if value := os.Getenv(name); value != "" {
			return value
		}
	}
	return ""
}
