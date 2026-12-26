package lang

import "golang.org/x/sys/windows"

// systemLanguage vrátí jazyk, ve kterém má uživatel Windows, např. cs-CZ.
func systemLanguage() string {
	names, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(names) == 0 {
		return ""
	}
	return names[0]
}
