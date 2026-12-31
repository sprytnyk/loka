package transfer

import (
	"fmt"
	"runtime"
	"strings"
	"unicode/utf8"
)

// SplitName checks a path from a transfer stream and splits it into names.
// It refuses anything that could reach outside the destination.
func SplitName(name string) ([]string, error) {
	trimmed := strings.TrimSuffix(name, "/")
	parts := strings.Split(trimmed, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\\\x00") {
			return nil, fmt.Errorf("Invalid path in transfer: %q", name)
		}
	}
	return parts, nil
}

// LocalName adapts a received name to this system.
func LocalName(name string) string {
	if runtime.GOOS == "windows" {
		return windowsName(name)
	}
	return name
}

// maxNameBytes is the longest file name most systems allow.
const maxNameBytes = 255

// numbered returns name with " (i)" before its extension: "a.txt" becomes
// "a (1).txt". Names that start with a dot keep it as part of the stem. The
// stem is shortened when the result would be longer than maxNameBytes.
func numbered(name string, i int) string {
	if i == 0 {
		return name
	}
	mark := fmt.Sprintf(" (%d)", i)
	stem, ext := name, ""
	if dot := strings.LastIndex(name, "."); dot > 0 && dot < len(name)-1 && len(name)-dot+len(mark) < maxNameBytes {
		stem, ext = name[:dot], name[dot:]
	}
	return cutToBytes(stem, maxNameBytes-len(mark)-len(ext)) + mark + ext
}

// cutToBytes shortens s to at most n bytes without splitting a character.
func cutToBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// windowsName changes a file name that Windows cannot use: it replaces
// characters Windows forbids, drops trailing spaces and dots, and puts "_"
// before reserved device names such as CON.
func windowsName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(name, " .")
	if name == "" {
		return "_"
	}
	stem, _, _ := strings.Cut(name, ".")
	if reservedNames[strings.ToUpper(strings.TrimRight(stem, " "))] {
		return "_" + name
	}
	return name
}

// reservedNames are the device names Windows reserves, with or without an
// extension.
var reservedNames = func() map[string]bool {
	names := map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}
	for _, n := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³"} {
		names["COM"+n] = true
		names["LPT"+n] = true
	}
	return names
}()
