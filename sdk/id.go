package sdk

import (
	"regexp"
	"strings"
)

var pluginID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]*$")

// Windows device names are reserved even with an extension or a space before it.
var windowsDevice = regexp.MustCompile(`(?i)^(CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|(COM|LPT)[1-9¹²³]) *(\.|$)`)

// ValidWindowsName checks the host’s portable file name restrictions.
func ValidWindowsName(name string) bool {
	return !windowsDevice.MatchString(name) && !strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ") &&
		!strings.ContainsAny(name, `<>:"/\|?*`) && strings.IndexFunc(name, func(r rune) bool { return r < 32 }) < 0
}

// ValidPluginID reports whether id can identify a plugin on all platforms.
func ValidPluginID(id string) bool {
	switch strings.ToLower(id) {
	case "apla.layout", "apla.settings", "apla.plugins", "apla.workspace", "apla.connection", "apla.notification", "apla.storage":
		return false
	}
	return pluginID.MatchString(id) && ValidWindowsName(id)
}
