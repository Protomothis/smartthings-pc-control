package useraction

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// windowsBase is the last element of a Windows path (an AUMID may be an
// exe's path).
func windowsBase(p string) string { return filepath.Base(p) }

// displayLanguageKorean is uiLanguageKorean on Windows: the user's first
// preferred UI language.
func displayLanguageKorean() bool {
	langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	return err == nil && len(langs) > 0 && strings.HasPrefix(strings.ToLower(langs[0]), "ko")
}
